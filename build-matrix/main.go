package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"sort"
	"strings"

	"github.com/Masterminds/semver/v3"
)

const (
	// Define the oldest major version we care about, we do not want to build image starting ansible 1.0
	minSupportedMajor = 7
	// Numbed of latest minor release to keep building
	maxSupportedMinor = 5
)

type pythonImage struct {
	version string
	base    string
	fips    string
}

// pythonImages is ordered from the oldest Python version.
var pythonImages = []pythonImage{
	{version: "3.12", base: "python:3.12-alpine", fips: "ghcr.io/spacelift-io/alpine-fips:python-latest"},
	{version: "3.13", base: "python:3.13-alpine", fips: "ghcr.io/spacelift-io/alpine-fips:python313-latest"},
}

const ansibleBuildFileURL = "https://raw.githubusercontent.com/ansible-community/ansible-build-data/main/%d/ansible-%d.build"

// buildRequirements maps a name in an ansible build file, such as "_python" or "amazon.aws", to its version range.
type buildRequirements map[string]string

// collections are the collections the image flavors install, by their names in the build files.
var collections = []string{"amazon.aws", "google.cloud", "azure.azcollection"}

// buildFileOverrides replaces ranges from the build files. Removing an entry changes what that major's images ship.
var buildFileOverrides = map[uint64]buildRequirements{
	8:  {"amazon.aws": ">=9.0.0,<10.0.0", "google.cloud": ">=1.5.1,<2.0.0", "azure.azcollection": ">=3.2.0,<4.0.0"},
	9:  {"amazon.aws": ">=9.0.0,<10.0.0", "google.cloud": ">=1.5.1,<2.0.0", "azure.azcollection": ">=3.2.0,<4.0.0"},
	10: {"amazon.aws": ">=9.0.0,<10.0.0", "google.cloud": ">=1.5.1,<2.0.0", "azure.azcollection": ">=3.2.0,<4.0.0"},
	11: {"amazon.aws": ">=10.0.0,<11.0.0"},
}

type buildSettings struct {
	collections map[string]string
	python      pythonImage
}

type ReleaseResponse struct {
	Releases map[string]any `json:"releases"`
}

type matrixVersion struct {
	Ansible        string            `json:"ansible"`
	AdditionalTags []string          `json:"additional_tags"`
	Collections    map[string]string `json:"collections"`
	BaseImage      string            `json:"base_image"`
	FIPSBaseImage  string            `json:"fips_base_image"`
}
type Matrix []matrixVersion

// This small script reads ansible versions from pypi and returns an aggregated list of deduplicated minor version.
// This is used to compute the build matrix in github to build all minor versions in parallel.
// This script will also find the latest minor version for every major to be able to tag the docker image dynamically.
// For example if we have the following version returned:
// - 10.1.1
// - 10.3.1
// - 10.4.3
// - 10.4.3.
// The script will return the following versions:
// - 10.1
// - 10.3
// - 10.4, additional_tags: 10
// We also only keep the latest 5 minor versions because we are limited to 256 jobs per workflow run
// Check main_test.go for a quick overview of the expected behavior.
func main() {
	resp, err := http.Get("https://pypi.org/pypi/ansible/json")
	if err != nil {
		log.Fatal(err)
	}

	matrixOutput := GenerateBuildMatrix(resp.Body, minSupportedMajor)
	if err := setBuildSettings(matrixOutput); err != nil {
		log.Fatal(err)
	}

	output, err := json.Marshal(matrixOutput)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(string(output))
}

func setBuildSettings(matrix Matrix) error {
	settingsByMajor := map[uint64]buildSettings{}
	for i, version := range matrix {
		major := semver.MustParse(version.Ansible).Major()
		settings, found := settingsByMajor[major]
		if !found {
			requirements, err := fetchBuildRequirements(major)
			if err != nil {
				return fmt.Errorf("build file of ansible %d: %w", major, err)
			}
			if settings, err = settingsFor(major, requirements); err != nil {
				return fmt.Errorf("ansible %d: %w", major, err)
			}
			settingsByMajor[major] = settings
		}
		matrix[i].Collections = settings.collections
		matrix[i].BaseImage = settings.python.base
		matrix[i].FIPSBaseImage = settings.python.fips
	}

	return nil
}

func fetchBuildRequirements(major uint64) (buildRequirements, error) {
	resp, err := http.Get(fmt.Sprintf(ansibleBuildFileURL, major, major))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get %s: %s", resp.Request.URL, resp.Status)
	}

	return parseBuildFile(resp.Body)
}

func parseBuildFile(buildFile io.Reader) (buildRequirements, error) {
	requirements := buildRequirements{}
	scanner := bufio.NewScanner(buildFile)
	for scanner.Scan() {
		if name, versions, found := strings.Cut(scanner.Text(), ":"); found {
			requirements[name] = strings.TrimSpace(versions)
		}
	}

	return requirements, scanner.Err()
}

func settingsFor(major uint64, requirements buildRequirements) (buildSettings, error) {
	maps.Copy(requirements, buildFileOverrides[major])

	python, err := oldestPythonFor(requirements["_python"])
	if err != nil {
		return buildSettings{}, err
	}

	settings := buildSettings{collections: map[string]string{}, python: python}
	for _, name := range collections {
		versions, found := requirements[name]
		if !found {
			return buildSettings{}, fmt.Errorf("no %s requirement", name)
		}
		settings.collections[name] = name + ":" + versions
	}

	return settings, nil
}

func oldestPythonFor(requirement string) (pythonImage, error) {
	constraint, err := semver.NewConstraint(requirement)
	if err != nil {
		return pythonImage{}, fmt.Errorf("parse python requirement %q: %w", requirement, err)
	}

	for _, python := range pythonImages {
		if constraint.Check(semver.MustParse(python.version)) {
			return python, nil
		}
	}

	return pythonImage{}, fmt.Errorf("no image in pythonImages satisfies python %s", requirement)
}

func GenerateBuildMatrix(reader io.Reader, minSupportedMajor uint64) Matrix {
	releases := ReleaseResponse{}
	if err := json.NewDecoder(reader).Decode(&releases); err != nil {
		log.Fatal(err)
	}

	var versions []*semver.Version

	for v := range releases.Releases {
		version, err := semver.NewVersion(v)
		if err != nil {
			log.Printf("Unable to parse version %s\n", v)
			continue
		}
		versions = append(versions, version)
	}

	sort.Slice(versions, func(i, j int) bool {
		return versions[j].LessThan(versions[i])
	})

	versionGroupedByMajor := make(map[int][]*semver.Version)
	// Just used for stable ordering
	var majorVersions []int

	for _, version := range versions {
		if version.Major() < minSupportedMajor {
			break
		}
		major := int(version.Major())
		if _, exists := versionGroupedByMajor[major]; !exists {
			majorVersions = append(majorVersions, major)
		}
		if len(versionGroupedByMajor[major]) < maxSupportedMinor {
			versionGroupedByMajor[major] = append(versionGroupedByMajor[major], version)
		}
	}

	sort.Sort(sort.Reverse(sort.IntSlice(majorVersions)))

	minorVersionDeduplication := map[string]any{}
	matrix := Matrix{}
	for j, majorVersion := range majorVersions {
		for i, version := range versionGroupedByMajor[majorVersion] {
			key := fmt.Sprintf("%d.%d", version.Major(), version.Minor())
			if _, exists := minorVersionDeduplication[key]; exists {
				continue
			}
			additionalTags := make([]string, 0)
			if i == 0 {
				additionalTags = append(additionalTags, fmt.Sprintf("%d", version.Major()))
				if j == 0 {
					additionalTags = append(additionalTags, "latest")
				}
			}

			minorVersionDeduplication[key] = struct{}{}
			matrix = append(matrix, matrixVersion{
				Ansible:        key,
				AdditionalTags: additionalTags,
			})
		}
	}

	return matrix
}
