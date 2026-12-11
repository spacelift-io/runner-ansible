package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateBuildMatrix(t *testing.T) {
	fakePythonVersions := ReleaseResponse{
		Releases: map[string][]releaseFile{
			"1.1.0":  nil,
			"1.1.1":  nil,
			"2.10.0": nil,
			"2.11.0": nil,
			"2.11.2": nil,
			"3.1.0":  nil,
			"3.1.1":  nil,
			"3.2.0":  nil,
			"3.3.0":  nil,
			"3.4.0":  nil,
			"3.5.0":  nil,
			"3.6.0":  nil,
		},
	}

	fakeJsonResponse, err := json.Marshal(fakePythonVersions)
	require.NoError(t, err)

	matrix, err := GenerateBuildMatrix(bytes.NewReader(fakeJsonResponse), 2)
	require.NoError(t, err)

	python := pythonImages[0]
	expectedMatrix := Matrix{
		{
			Ansible:        "3.6",
			AdditionalTags: []string{"3", "latest"},
			AmazonAWS:      "",
			BaseImage:      python.base,
			FIPSBaseImage:  python.fips,
		},
		{
			Ansible:        "3.5",
			AdditionalTags: []string{},
			AmazonAWS:      "",
			BaseImage:      python.base,
			FIPSBaseImage:  python.fips,
		},
		{
			Ansible:        "3.4",
			AdditionalTags: []string{},
			AmazonAWS:      "",
			BaseImage:      python.base,
			FIPSBaseImage:  python.fips,
		},
		{
			Ansible:        "3.3",
			AdditionalTags: []string{},
			AmazonAWS:      "",
			BaseImage:      python.base,
			FIPSBaseImage:  python.fips,
		},
		{
			Ansible:        "3.2",
			AdditionalTags: []string{},
			AmazonAWS:      "",
			BaseImage:      python.base,
			FIPSBaseImage:  python.fips,
		},
		{
			Ansible:        "2.11",
			AdditionalTags: []string{"2"},
			AmazonAWS:      "",
			BaseImage:      python.base,
			FIPSBaseImage:  python.fips,
		},
		{
			Ansible:        "2.10",
			AdditionalTags: []string{},
			AmazonAWS:      "",
			BaseImage:      python.base,
			FIPSBaseImage:  python.fips,
		},
	}
	assert.Equal(t, expectedMatrix, matrix)
}

func TestGenerateBuildMatrix_PythonImages(t *testing.T) {
	fakePythonVersions := ReleaseResponse{
		Releases: map[string][]releaseFile{
			"10.7.0": {{RequiresPython: ">=3.10"}},
			"15.1.0": {{RequiresPython: ">=3.13"}},
		},
	}

	fakeJsonResponse, err := json.Marshal(fakePythonVersions)
	require.NoError(t, err)

	matrix, err := GenerateBuildMatrix(bytes.NewReader(fakeJsonResponse), 10)
	require.NoError(t, err)

	expectedMatrix := Matrix{
		{
			Ansible:        "15.1",
			AdditionalTags: []string{"15", "latest"},
			BaseImage:      "python:3.13-alpine",
			FIPSBaseImage:  "ghcr.io/spacelift-io/alpine-fips:python313-latest",
		},
		{
			Ansible:        "10.7",
			AdditionalTags: []string{"10"},
			BaseImage:      "python:3.12-alpine",
			FIPSBaseImage:  "ghcr.io/spacelift-io/alpine-fips:python-latest",
		},
	}
	assert.Equal(t, expectedMatrix, matrix)
}

func TestGenerateBuildMatrix_NoPythonImage(t *testing.T) {
	fakePythonVersions := ReleaseResponse{
		Releases: map[string][]releaseFile{
			"16.0.0": {{RequiresPython: ">=3.99"}},
		},
	}

	fakeJsonResponse, err := json.Marshal(fakePythonVersions)
	require.NoError(t, err)

	_, err = GenerateBuildMatrix(bytes.NewReader(fakeJsonResponse), 10)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "16.0.0")
	assert.Contains(t, err.Error(), ">=3.99")
}

func TestParseAmazonAWSRequirement(t *testing.T) {
	buildFile := `_ansible_version: 15
_ansible_core_version: 2.22.0
_python: >=3.13
amazon.aws: >=12.0.0,<13.0.0
ansible.netcommon: >=8.0.0,<9.0.0
`
	requirement, err := parseAmazonAWSRequirement(strings.NewReader(buildFile))
	require.NoError(t, err)
	assert.Equal(t, "amazon.aws:>=12.0.0,<13.0.0", requirement)

	_, err = parseAmazonAWSRequirement(strings.NewReader("_ansible_version: 15\n"))
	assert.Error(t, err)
}
