package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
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

var pythonImages = []pythonImage{
	{version: "3.12", base: "python:3.12-alpine", fips: "ghcr.io/spacelift-io/alpine-fips:python-latest"},
	{version: "3.13", base: "python:3.13-alpine", fips: "ghcr.io/spacelift-io/alpine-fips:python313-latest"},
}

// amazonAWSOverrides holds the majors whose images ship a newer amazon.aws than their ansible release
// bundles. Removing an entry downgrades amazon.aws in that major's images.
var amazonAWSOverrides = map[uint64]string{
	8:  "amazon.aws:>=9.0.0,<10.0.0",
	9:  "amazon.aws:>=9.0.0,<10.0.0",
	10: "amazon.aws:>=9.0.0,<10.0.0",
	11: "amazon.aws:>=10.0.0,<11.0.0",
}

const ansibleBuildFileURL = "https://raw.githubusercontent.com/ansible-community/ansible-build-data/main/%d/ansible-%d.build"

type ReleaseResponse struct {
	Releases map[string][]releaseFile `json:"releases"`
}

type releaseFile struct {
	RequiresPython string `json:"requires_python"`
}

type matrixVersion struct {
	Ansible        string   `json:"ansible"`
	AdditionalTags []string `json:"additional_tags"`
	AmazonAWS      string   `json:"amazon_aws"`
	BaseImage      string   `json:"base_image"`
	FIPSBaseImage  string   `json:"fips_base_image"`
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

	matrixOutput, err := GenerateBuildMatrix(resp.Body, minSupportedMajor)
	if err != nil {
		log.Fatal(err)
	}
	if err := setAmazonAWSRequirements(matrixOutput); err != nil {
		log.Fatal(err)
	}

	output, err := json.Marshal(matrixOutput)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(string(output))
}

func setAmazonAWSRequirements(matrix Matrix) error {
	requirements := map[uint64]string{}
	for i, version := range matrix {
		major := semver.MustParse(version.Ansible).Major()
		if _, found := requirements[major]; !found {
			requirement, err := amazonAWSRequirement(major)
			if err != nil {
				return fmt.Errorf("amazon.aws requirement of ansible %s: %w", version.Ansible, err)
			}
			requirements[major] = requirement
		}
		matrix[i].AmazonAWS = requirements[major]
	}

	return nil
}

func amazonAWSRequirement(major uint64) (string, error) {
	if requirement, found := amazonAWSOverrides[major]; found {
		return requirement, nil
	}

	resp, err := http.Get(fmt.Sprintf(ansibleBuildFileURL, major, major))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("get %s: %s", resp.Request.URL, resp.Status)
	}

	return parseAmazonAWSRequirement(resp.Body)
}

func parseAmazonAWSRequirement(buildFile io.Reader) (string, error) {
	scanner := bufio.NewScanner(buildFile)
	for scanner.Scan() {
		if versions, found := strings.CutPrefix(scanner.Text(), "amazon.aws:"); found {
			return "amazon.aws:" + strings.TrimSpace(versions), nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}

	return "", errors.New("the ansible build file has no amazon.aws entry")
}

func oldestPythonFor(requiresPython string) (pythonImage, error) {
	if requiresPython == "" {
		return pythonImages[0], nil
	}

	constraint, err := semver.NewConstraint(requiresPython)
	if err != nil {
		return pythonImage{}, fmt.Errorf("parse requires_python %q: %w", requiresPython, err)
	}

	for _, python := range pythonImages {
		if constraint.Check(semver.MustParse(python.version)) {
			return python, nil
		}
	}

	return pythonImage{}, fmt.Errorf("no image in pythonImages satisfies requires_python %q", requiresPython)
}

func GenerateBuildMatrix(reader io.Reader, minSupportedMajor uint64) (Matrix, error) {
	releases := ReleaseResponse{}
	if err := json.NewDecoder(reader).Decode(&releases); err != nil {
		return nil, err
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
			var requiresPython string
			if files := releases.Releases[version.Original()]; len(files) > 0 {
				requiresPython = files[0].RequiresPython
			}
			python, err := oldestPythonFor(requiresPython)
			if err != nil {
				return nil, fmt.Errorf("ansible %s: %w", version.Original(), err)
			}
			matrix = append(matrix, matrixVersion{
				Ansible:        key,
				AdditionalTags: additionalTags,
				BaseImage:      python.base,
				FIPSBaseImage:  python.fips,
			})
		}
	}

	return matrix, nil
}
