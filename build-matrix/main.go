package main

import (
	"encoding/json"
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

type pythonImages struct {
	base string
	fips string
}

var (
	python312 = pythonImages{base: "python:3.12-alpine", fips: "ghcr.io/spacelift-io/alpine-fips:python-latest"}
	python313 = pythonImages{base: "python:3.13-alpine", fips: "ghcr.io/spacelift-io/alpine-fips:python313-latest"}
)

type ansibleMajor struct {
	// python must satisfy the requires_python of the ansible release on PyPI.
	python pythonImages
	// amazonAWS is the amazon.aws major that suits the ansible-core of this major.
	// Every ansible release bundles a copy of amazon.aws, and each range here holds the major that
	// its ansible bundles. It's a defensible check, because of aws conflicts we've
	// experienced in the past
	amazonAWS string
}

var ansibleMajors = map[uint64]ansibleMajor{
	7:  {python: python312, amazonAWS: "amazon.aws:>=9.0.0,<10.0.0"},
	8:  {python: python312, amazonAWS: "amazon.aws:>=9.0.0,<10.0.0"},
	9:  {python: python312, amazonAWS: "amazon.aws:>=9.0.0,<10.0.0"},
	10: {python: python312, amazonAWS: "amazon.aws:>=9.0.0,<10.0.0"},
	11: {python: python312, amazonAWS: "amazon.aws:>=10.0.0,<11.0.0"},
	12: {python: python312, amazonAWS: "amazon.aws:>=10.0.0,<11.0.0"},
	13: {python: python312, amazonAWS: "amazon.aws:>=10.0.0,<11.0.0"},
	14: {python: python312, amazonAWS: "amazon.aws:>=11.0.0,<12.0.0"},
	15: {python: python313, amazonAWS: "amazon.aws:>=12.0.0,<13.0.0"},
}

type ReleaseResponse struct {
	Releases map[string]any `json:"releases"`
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

	matrixOutput := GenerateBuildMatrix(resp.Body, minSupportedMajor)
	if err := validateMatrix(matrixOutput); err != nil {
		log.Fatal(err)
	}

	output, err := json.Marshal(matrixOutput)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(string(output))
}

// validateMatrix rejects a matrix that holds an ansible version with incomplete build settings.
func validateMatrix(matrix Matrix) error {
	var missing []string
	for _, version := range matrix {
		if version.AmazonAWS == "" || version.BaseImage == "" || version.FIPSBaseImage == "" {
			missing = append(missing, version.Ansible)
		}
	}

	if len(missing) > 0 {
		return fmt.Errorf("no build settings for ansible %s, add the major to ansibleMajors", strings.Join(missing, ", "))
	}

	return nil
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
			settings := ansibleMajors[version.Major()]
			matrix = append(matrix, matrixVersion{
				Ansible:        key,
				AdditionalTags: additionalTags,
				AmazonAWS:      settings.amazonAWS,
				BaseImage:      settings.python.base,
				FIPSBaseImage:  settings.python.fips,
			})
		}
	}

	return matrix
}
