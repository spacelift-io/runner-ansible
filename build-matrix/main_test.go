package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateBuildMatrix(t *testing.T) {
	fakePythonVersions := ReleaseResponse{
		Releases: map[string]any{
			"1.1.0":  struct{}{},
			"1.1.1":  struct{}{},
			"2.10.0": struct{}{},
			"2.11.0": struct{}{},
			"2.11.2": struct{}{},
			"3.1.0":  struct{}{},
			"3.1.1":  struct{}{},
			"3.2.0":  struct{}{},
			"3.3.0":  struct{}{},
			"3.4.0":  struct{}{},
			"3.5.0":  struct{}{},
			"3.6.0":  struct{}{},
		},
	}

	fakeJsonResponse, err := json.Marshal(fakePythonVersions)
	require.NoError(t, err)

	matrix := GenerateBuildMatrix(bytes.NewReader(fakeJsonResponse), 2)
	expectedMatrix := Matrix{
		{
			Ansible:        "3.6",
			AdditionalTags: []string{"3", "latest"},
			AmazonAWS:      "",
		},
		{
			Ansible:        "3.5",
			AdditionalTags: []string{},
			AmazonAWS:      "",
		},
		{
			Ansible:        "3.4",
			AdditionalTags: []string{},
			AmazonAWS:      "",
		},
		{
			Ansible:        "3.3",
			AdditionalTags: []string{},
			AmazonAWS:      "",
		},
		{
			Ansible:        "3.2",
			AdditionalTags: []string{},
			AmazonAWS:      "",
		},
		{
			Ansible:        "2.11",
			AdditionalTags: []string{"2"},
			AmazonAWS:      "",
		},
		{
			Ansible:        "2.10",
			AdditionalTags: []string{},
			AmazonAWS:      "",
		},
	}
	assert.Equal(t, expectedMatrix, matrix)
}

func newestMappedMajor() uint64 {
	var newest uint64
	for major := range ansibleMajors {
		newest = max(newest, major)
	}
	return newest
}

func TestGenerateBuildMatrix_AnsibleMajors(t *testing.T) {
	// A major nobody has mapped yet. It comes out empty, and validateMatrix rejects it.
	unmapped := newestMappedMajor() + 1

	fakePythonVersions := ReleaseResponse{
		Releases: map[string]any{
			"10.7.0":                        struct{}{},
			"13.8.0":                        struct{}{},
			"14.3.1":                        struct{}{},
			fmt.Sprintf("%d.0.0", unmapped): struct{}{},
		},
	}

	fakeJsonResponse, err := json.Marshal(fakePythonVersions)
	require.NoError(t, err)

	matrix := GenerateBuildMatrix(bytes.NewReader(fakeJsonResponse), 10)

	expectedSettings := map[string]ansibleMajor{
		"10.7":                        ansibleMajors[10],
		"13.8":                        ansibleMajors[13],
		"14.3":                        ansibleMajors[14],
		fmt.Sprintf("%d.0", unmapped): {},
	}

	require.Len(t, matrix, len(expectedSettings))
	for _, version := range matrix {
		expected, found := expectedSettings[version.Ansible]
		require.True(t, found, "unexpected ansible version %s in the matrix", version.Ansible)
		assert.Equal(t, expected.amazonAWS, version.AmazonAWS, "amazon.aws requirement of ansible %s", version.Ansible)
		assert.Equal(t, expected.python.base, version.BaseImage, "base image of ansible %s", version.Ansible)
		assert.Equal(t, expected.python.fips, version.FIPSBaseImage, "fips base image of ansible %s", version.Ansible)
	}

	assert.Error(t, validateMatrix(matrix), "an unmapped ansible major must fail the matrix job")
}

// TestAnsibleMajorsCoverSupportedMajors checks that the map holds complete settings for every ansible
// major from minSupportedMajor up to the newest major the map knows, with no gap in between.
// A unit test cannot see a new ansible release. A major that appears upstream is caught by
// validateMatrix instead, which fails the matrix job.
func TestAnsibleMajorsCoverSupportedMajors(t *testing.T) {
	newestMajor := newestMappedMajor()
	require.Greater(t, newestMajor, uint64(minSupportedMajor), "the map must cover more than one ansible major")

	for major := uint64(minSupportedMajor); major <= newestMajor; major++ {
		settings := ansibleMajors[major]
		assert.NotEmpty(t, settings.amazonAWS, "ansible %d has no amazon.aws requirement", major)
		assert.NotEmpty(t, settings.python.base, "ansible %d has no base image", major)
		assert.NotEmpty(t, settings.python.fips, "ansible %d has no fips base image", major)
	}
}

func TestValidateMatrix(t *testing.T) {
	settings := ansibleMajors[14]
	complete := Matrix{{Ansible: "14.3", AmazonAWS: settings.amazonAWS, BaseImage: settings.python.base, FIPSBaseImage: settings.python.fips}}
	assert.NoError(t, validateMatrix(complete))

	// An ansible major nobody has mapped yet reaches the matrix with empty settings.
	unmapped := Matrix{{Ansible: "16.0"}}
	err := validateMatrix(unmapped)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "16.0")
	assert.Contains(t, err.Error(), "ansibleMajors")
}
