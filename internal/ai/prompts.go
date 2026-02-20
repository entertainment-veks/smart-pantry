package ai

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"text/template"
)

// Prompt loads a prompt template from {dir}/{name}.txt and renders it with data.
// Template syntax: {{.VariableName}}
func Prompt(dir, name string, data any) (string, error) {
	path := filepath.Join(dir, name+".txt")
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("prompt %q not found at %s: %w", name, path, err)
	}
	tmpl, err := template.New(name).Parse(string(content))
	if err != nil {
		return "", fmt.Errorf("invalid prompt template %q: %w", name, err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("failed to render prompt %q: %w", name, err)
	}
	return buf.String(), nil
}
