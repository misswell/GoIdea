package adapter

import (
	"reflect"
	"testing"

	"mayoi/internal/openidea"
)

func TestGoRunFormUsesBackendContract(t *testing.T) {
	cfg := &openidea.RunConfig{ID: "new", Kind: "go-test"}
	got := ApplyRunTypeForm(cfg, map[string]string{"goKind": "test", "scope": "package", "target": "./...", "programArgs": `-name "two words"`})
	if got.Kind != "go" || !got.IsTest || got.Params["programArgv"] != `["-name","two words"]` {
		t.Fatalf("incorrect backend configuration: %#v", got)
	}
	if !reflect.DeepEqual(got.Args, []string{"test", "./...", "-args", "-name", "two words"}) {
		t.Fatalf("test args = %v", got.Args)
	}
	template := ApplyRunTypeForm(&openidea.RunConfig{ID: "template:go-test", Kind: "go-test"}, map[string]string{"goKind": "test"})
	if template.Kind != "go-test" {
		t.Fatalf("template kind = %s", template.Kind)
	}
}

func TestRunTypeFormPreservesLegacyCommand(t *testing.T) {
	cases := []openidea.RunConfig{
		{Kind: "cargo", Command: "cargo", Args: []string{"run"}, Params: map[string]any{"subcommand": "run"}},
		{Kind: "program", Command: "echo hello"},
		{Kind: "godot", Command: "godot", Args: []string{"--path", "game"}},
		{Kind: "npm", Command: "npm", Args: []string{"run"}},
	}
	for _, cfg := range cases {
		if form := RunTypeForm(&cfg); form != nil {
			t.Errorf("%s: unreproducible command has form %v", cfg.Kind, form)
		}
	}
}

func TestGoBuildFormPreservesCwdAndProgramArgs(t *testing.T) {
	cwd := "old-dir"
	cfg := &openidea.RunConfig{Kind: "go", Cwd: &cwd}
	got := ApplyRunTypeForm(cfg, map[string]string{"goKind": "build", "target": ".", "module": "module", "runAfterBuild": "true", "programArgs": `"hello world"`})
	if got.CwdOr("") != cwd || got.Params["programArgv"] != `["hello world"]` {
		t.Fatalf("unexpected result: %#v", got)
	}
}

func TestValidateRunTypeFormVisibleRequiredFields(t *testing.T) {
	cases := []struct {
		name, kind, field, message string
		params                     map[string]string
	}{
		{"shell file", "shell", "path", "Script path is required", map[string]string{"mode": "file", "interpreter": "bash"}},
		{"shell text", "shell", "script", "Script text is required", map[string]string{"mode": "text", "path": "unused.sh"}},
		{"program", "program", "program", "Executable is required", map[string]string{"arguments": "--help"}},
		{"npm run", "npm", "script", "Script is required", map[string]string{"command": "run"}},
		{"bun test", "bun", "script", "", map[string]string{"command": "test"}},
		{"pytest", "pytest", "command", "Command is required", map[string]string{"command": " "}},
		{"Go build", "go", "target", "Target is required", map[string]string{"goKind": "build", "scope": "file"}},
		{"multiple Go test files", "go-test", "target", "Select one Go test file", map[string]string{"goKind": "test", "scope": "file", "target": "a_test.go|b_test.go"}},
		{"multiple Go build files", "go", "target", "", map[string]string{"goKind": "build", "scope": "file", "target": "a.go|b.go"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := ApplyRunTypeForm(&openidea.RunConfig{ID: "config", Name: tc.name, Kind: tc.kind}, tc.params)
			if got := ValidateConfig(cfg, nil)[tc.field]; got != tc.message {
				t.Fatalf("%s error = %q, want %q", tc.field, got, tc.message)
			}
		})
	}
}
