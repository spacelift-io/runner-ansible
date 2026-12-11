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
		},
		{
			Ansible:        "3.5",
			AdditionalTags: []string{},
		},
		{
			Ansible:        "3.4",
			AdditionalTags: []string{},
		},
		{
			Ansible:        "3.3",
			AdditionalTags: []string{},
		},
		{
			Ansible:        "3.2",
			AdditionalTags: []string{},
		},
		{
			Ansible:        "2.11",
			AdditionalTags: []string{"2"},
		},
		{
			Ansible:        "2.10",
			AdditionalTags: []string{},
		},
	}
	assert.Equal(t, expectedMatrix, matrix)
}

func TestSettingsFor(t *testing.T) {
	buildFile := `_ansible_version: 15
_ansible_core_version: 2.22.0
_python: >=3.13
amazon.aws: >=12.0.0,<13.0.0
ansible.netcommon: >=8.0.0,<9.0.0
azure.azcollection: >=4.2.0,<5.0.0
google.cloud: >=1.15.0,<2.0.0
`
	requirements, err := parseBuildFile(strings.NewReader(buildFile))
	require.NoError(t, err)

	settings, err := settingsFor(15, requirements)
	require.NoError(t, err)
	assert.Equal(t, buildSettings{
		collections: map[string]string{
			"amazon.aws":         "amazon.aws:>=12.0.0,<13.0.0",
			"google.cloud":       "google.cloud:>=1.15.0,<2.0.0",
			"azure.azcollection": "azure.azcollection:>=4.2.0,<5.0.0",
		},
		python: pythonImages[1],
	}, settings)

	settings, err = settingsFor(11, buildRequirements{
		"_python":            ">=3.11",
		"amazon.aws":         ">=9.0.0,<10.0.0",
		"google.cloud":       ">=1.4.0,<2.0.0",
		"azure.azcollection": ">=3.0.0,<4.0.0",
	})
	require.NoError(t, err)
	assert.Equal(t, buildSettings{
		collections: map[string]string{
			"amazon.aws":         "amazon.aws:>=10.0.0,<11.0.0",
			"google.cloud":       "google.cloud:>=1.4.0,<2.0.0",
			"azure.azcollection": "azure.azcollection:>=3.0.0,<4.0.0",
		},
		python: pythonImages[0],
	}, settings)

	_, err = settingsFor(16, buildRequirements{"_python": ">=3.99"})
	assert.ErrorContains(t, err, ">=3.99")
}
