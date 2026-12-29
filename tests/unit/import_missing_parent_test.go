package miya_test

import (
	"errors"
	"strings"
	"testing"

	miya "github.com/zipreport/miya"
	"github.com/zipreport/miya/loader"
	"github.com/zipreport/miya/runtime"
)

func TestIssue27ParentResolution(t *testing.T) {
	sl := loader.NewStringLoader(loader.NewDirectTemplateParser())
	for name, src := range map[string]string{
		"base":   `unquoted`,
		"quoted": `{% extends '"base"' %}`,
		"a":      `{% extends "b" %}`,
		"b":      `{% extends "a" %}`,
		"before": `{% set v = 1/0 %}{% extends "nope" %}`,
		"after":  `{% extends "nope" %}{% set v = 1/0 %}`,
		"vars":   `{% set parent = "base" %}{% set v = "A" %}{% extends parent %}{% set v = v ~ "B" %}`,
	} {
		sl.AddTemplate(name, src)
	}
	env := miya.NewEnvironment(miya.WithLoader(sl))
	for _, tt := range []struct{ name, src, missing, message string }{
		{"quoted_render", `{% extends '"base"' %}`, `"base"`, ""},
		{"quoted_conditional", `{% if true %}{% extends '"base"' %}{% endif %}`, `"base"`, ""},
		{"quoted_import", `{% import "quoted" as m %}`, `"base"`, ""},
		{"cycle_render", `{% extends "a" %}`, "", "circular inheritance detected: a"},
		{"cycle_import", `{% import "a" as m %}`, "", "circular inheritance detected: a"},
		{"error_before_extends", `{% import "before" as m %}`, "", "division by zero"},
		{"error_after_extends", `{% from "after" import v %}`, "nope", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := env.RenderString(tt.src, miya.NewContext())
			if err == nil {
				t.Fatalf("expected an error, got %q", got)
			}
			if tt.missing != "" {
				var nf *runtime.TemplateNotFoundError
				if !errors.As(err, &nf) || nf.Name != tt.missing {
					t.Errorf("expected missing template %q, got %v", tt.missing, err)
				}
			} else if !strings.Contains(err.Error(), tt.message) {
				t.Errorf("expected %q, got %v", tt.message, err)
			}
		})
	}
	t.Run("assignments_across_extends", func(t *testing.T) {
		got, err := env.RenderString(`{% from "vars" import v %}{{ v }}`, miya.NewContext())
		if err != nil || got != "AB" {
			t.Fatalf("got %q, %v, want AB", got, err)
		}
	})
}

// Issue #12: importing a template whose {% extends %} parent is missing or
// broken fails, as in Jinja2.
func TestIssue12ImportMissingParent(t *testing.T) {
	sl := loader.NewStringLoader(loader.NewDirectTemplateParser())
	for n, s := range map[string]string{
		"ext.html":    `{% extends "nope.html" %}{% macro f() %}x{% endmacro %}`,
		"bad.html":    `{% extends "broken.html" %}{% macro f() %}x{% endmacro %}`,
		"broken.html": `{% if %}`,
		"ok.html":     `{% extends "okbase.html" %}{% macro f() %}x{% endmacro %}`,
		"okbase.html": `{% macro g() %}g{% endmacro %}`,
		"deep.html":   `{% extends "mid.html" %}{% macro f() %}x{% endmacro %}`,
		"mid.html":    `{% extends "nope.html" %}`,
		"self.html":   `{% extends "self.html" %}{% macro f() %}x{% endmacro %}`,
		"dyn.html":    `{% extends p %}{% macro f() %}x{% endmacro %}`,
	} {
		sl.AddTemplate(n, s)
	}
	env := miya.NewEnvironment(miya.WithLoader(sl))

	// Jinja2 3.1.6 raises TemplateNotFound, TemplateSyntaxError or RecursionError
	errs := []struct {
		name, src, names, contains string
		wantIs                     error
	}{
		{"claim1_import_missing_parent", `{% import "ext.html" as m %}[{{ m.f() }}]`, "nope.html", "", runtime.ErrTemplateNotFound},
		{"claim2_from_missing_parent", `{% from "ext.html" import f %}[{{ f() }}]`, "nope.html", "", runtime.ErrTemplateNotFound},
		{"claim3_import_broken_parent", `{% import "bad.html" as m %}[{{ m.f() }}]`, "broken.html", "", nil},
		{"missing_grandparent", `{% import "deep.html" as m %}[{{ m.f() }}]`, "nope.html", "", runtime.ErrTemplateNotFound},
		{"extends_itself", `{% import "self.html" as m %}[{{ m.f() }}]`, "self.html", "circular inheritance detected", nil},
		// a parent named by an expression is evaluated; p is undefined here
		{"dynamic_parent_undefined", `{% import "dyn.html" as m %}[{{ m.f() }}]`, "dyn.html", "dynamic template name must be a string", nil},
	}
	for _, tt := range errs {
		t.Run(tt.name, func(t *testing.T) {
			got, err := env.RenderString(tt.src, miya.NewContext())
			if err == nil {
				t.Fatalf("want an error, got %q", got)
			}
			if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
				t.Errorf("error does not wrap %v: %v", tt.wantIs, err)
			}
			if tt.wantIs == nil && errors.Is(err, runtime.ErrTemplateNotFound) {
				t.Errorf("error is reported as not found: %v", err)
			}
			var nf *runtime.TemplateNotFoundError
			if errors.As(err, &nf) && nf.Name != tt.names {
				t.Errorf("not-found error names %q, want %q", nf.Name, tt.names)
			}
			if !strings.Contains(err.Error(), tt.contains) {
				t.Errorf("error does not say %q: %v", tt.contains, err)
			}
			if n := strings.Count(err.Error(), `"`+tt.names+`"`); n != 1 {
				t.Errorf("%q appears %d times, want 1: %v", tt.names, n, err)
			}
		})
	}

	renders := []struct{ name, src, want string }{
		{"claim4_existing_parent_exports_child_macros", `{% import "ok.html" as m %}[{{ m.f() }}]`, "[x]"},
		{"from_existing_parent", `{% from "ok.html" import f %}[{{ f() }}]`, "[x]"},
	}
	for _, tt := range renders {
		t.Run(tt.name, func(t *testing.T) {
			got, err := env.RenderString(tt.src, miya.NewContext())
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
