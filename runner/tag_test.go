package runner

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"gokins/models"
)

func TestBuildHistoryTagsFixedAndTemplate(t *testing.T) {
	job := models.Job{JobName: "deploy", Parameters: []models.Parameter{
		{Type: "Tag", TagMode: "fixed", TagTemplate: "正式发布"},
		{Type: "Tag", TagMode: "template", TagTemplate: "${VERSION}-${PLATFORM}-${BUILD_ID}-${BUILD_STATUS}"},
	}}
	got := buildHistoryTags(job, nil, map[string]string{"VERSION": "v1.2", "PLATFORM": "android"}, "", 12, "SUCCESS", time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	want := "正式发布 · v1.2-android-12-SUCCESS"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestBuildHistoryTagsRegexNamedAndNumericCapture(t *testing.T) {
	path := filepath.Join(t.TempDir(), "build.log")
	if err := os.WriteFile(path, []byte("部署完成：version=v2.3.4 build=88"), 0600); err != nil {
		t.Fatal(err)
	}
	job := models.Job{Parameters: []models.Parameter{
		{Type: "Tag", TagMode: "regex", TagPattern: `version=(?P<version>v[0-9.]+)`, TagTemplate: `${version}`},
		{Type: "Tag", TagMode: "regex", TagPattern: `build=([0-9]+)`, TagTemplate: `#${1}`},
	}}
	got := buildHistoryTags(job, nil, nil, path, 1, "SUCCESS", time.Now())
	if got != "v2.3.4 · #88" {
		t.Fatalf("unexpected tags: %q", got)
	}
}

func TestBuildHistoryTagsInvalidOrMissingRegexDoesNotFail(t *testing.T) {
	job := models.Job{Parameters: []models.Parameter{
		{Type: "Tag", TagMode: "regex", TagPattern: "[", TagTemplate: "${1}"},
		{Type: "Tag", TagMode: "regex", TagPattern: "not-found", TagTemplate: "${1}"},
	}}
	if got := buildHistoryTags(job, nil, nil, "", 1, "FAILED", time.Now()); got != "" {
		t.Fatalf("expected empty tag, got %q", got)
	}
}

func TestParseJobEnvironmentSkipsTag(t *testing.T) {
	job := models.Job{Parameters: []models.Parameter{
		{Type: "Tag", Name: "HISTORY_TAG", TagMode: "fixed", TagTemplate: "release"},
		{Type: "String", Name: "VERSION", DefaultValue: "v1"},
	}}
	env := parseJobEnvironment(job, map[string]string{"HISTORY_TAG": "runtime", "VERSION": "v2"})
	if _, ok := env["HISTORY_TAG"]; ok {
		t.Fatal("Tag parameter must not be injected into environment")
	}
	if env["VERSION"] != "v2" {
		t.Fatalf("normal parameter should remain available, got %q", env["VERSION"])
	}
}
