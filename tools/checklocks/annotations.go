// Copyright 2020 The gVisor Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package checklocks

import (
	"fmt"
	"go/ast"
	"go/token"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"
)

// annotationNames maps the old annotation prefixes to the names of
// annotations, which are also the names of the new-style directives.
//
// An old-style annotation is a comment beginning with one of the prefixes,
// for example "// +checklocks:mu". Its argument is the text following the
// prefix. A new-style annotation is a directive whose tool is "checklocks",
// for example "//checklocks:guard mu". Its argument is the directive's
// arguments.
var annotationNames = []struct{ prefix, name string }{
	{"// +checklocks:", "guard"},
	{"// +checklocksread:", "read"},
	{"// +checklocksreadany", "readany"},
	{"// +checklocksacquire:", "acquire"},
	{"// +checklocksacquireread:", "acquireread"},
	{"// +checklocksrelease:", "release"},
	{"// +checklocksreleaseread:", "releaseread"},
	{"// +checklocksexclude:", "exclude"},
	{"// +checklocksexcludewrite:", "excludewrite"},
	{"// +checklocksignore", "ignore"},
	{"// +checklocksforce", "force"},
	{"// +checklocksfail", "fail"},
	{"// +checklocksalias:", "alias"},
	{"// +checkatomic", "atomic"},
}

// An annotation is a checklocks annotation, in either form.
type annotation struct {
	name string
	arg  string
	pos  token.Pos      // of the comment
	dir  *ast.Directive // the new-style directive, or nil
}

// oldAnnotations returns the old-style annotations in the comment groups.
func oldAnnotations(groups ...*ast.CommentGroup) []annotation {
	var anns []annotation
	for _, cg := range groups {
		if cg == nil {
			continue
		}
		for _, c := range cg.List {
			// As before, a comment may match more than one prefix
			// (for example, "// +checkatomicignore" is "atomic").
			for _, an := range annotationNames {
				if arg, ok := strings.CutPrefix(c.Text, an.prefix); ok {
					anns = append(anns, annotation{name: an.name, arg: arg, pos: c.Slash})
				}
			}
		}
	}
	return anns
}

// newAnnotation converts a new-style directive to an annotation.
// The argument of fail is given the old "=" form expected by addFailures.
func newAnnotation(d ast.Directive) annotation {
	arg := d.Args
	if d.Name == "fail" && arg != "" {
		arg = "=" + arg
	}
	return annotation{name: d.Name, arg: arg, pos: d.Slash, dir: &d}
}

// annotations returns the annotations in the comment groups (old style)
// and those associated with the nodes (new style).
func (pc *passContext) annotations(groups []*ast.CommentGroup, nodes ...ast.Node) []annotation {
	anns := oldAnnotations(groups...)
	for _, n := range nodes {
		for _, d := range pc.directives.ForNode(n) {
			anns = append(anns, newAnnotation(d))
		}
	}
	return anns
}

// directiveNames returns the names of the new-style directives.
func directiveNames() []string {
	var names []string
	for _, an := range annotationNames {
		if !slices.Contains(names, an.name) {
			names = append(names, an.name)
		}
	}
	return names
}

// checkDirectives reports malformed, misplaced and unknown new-style
// directives.
func (pc *passContext) checkDirectives() {
	for _, err := range pc.directives.Errors() {
		pc.pass.Report(analysis.Diagnostic{Pos: err.Pos, End: err.End, Message: err.Msg})
	}
	names := directiveNames()
	for d := range pc.directives.All() {
		if !slices.Contains(names, d.Name) {
			pc.pass.Report(analysis.Diagnostic{Pos: d.Slash, End: d.End(), Message: fmt.Sprintf("unknown directive //%s:%s", d.Tool, d.Name)})
		}
	}
}

// failData indicates an expected failure.
type failData struct {
	pos   token.Pos
	wants []string
}

// positionKey is a simple position string.
type positionKey string

// positionKey converts from a token.Pos to a key we can use to track failures
// as the position of the failure annotation is not the same as the position of
// the actual failure (different column/offsets). Hence we ignore these fields
// and only use the file/line numbers to track failures.
func (pc *passContext) positionKey(pos token.Pos) positionKey {
	position := pc.pass.Fset.Position(pos)
	return positionKey(fmt.Sprintf("%s:%d", position.Filename, position.Line))
}

// addFailures adds an expected failure.
func (pc *passContext) addFailures(pos token.Pos, s string) {
	s, want, ok := strings.Cut(s, "=")
	if !ok && s != "" {
		pc.pass.Reportf(pos, "unable to parse failure annotation %q", s)
		return
	}
	pc.failures[pc.positionKey(pos)] = &failData{
		pos:   pos,
		wants: strings.Split(want, "|"),
	}
}

// addExemption adds an exemption.
func (pc *passContext) addExemption(pos token.Pos) {
	pc.exemptions[pc.positionKey(pos)] = struct{}{}
}

// addForce adds a force annotation.
func (pc *passContext) addForce(pos token.Pos) {
	pc.forced[pc.positionKey(pos)] = struct{}{}
}

// maybeFail checks a potential failure against a specific failure map.
func (pc *passContext) maybeFail(pos token.Pos, fmtStr string, args ...any) {
	if fd, ok := pc.failures[pc.positionKey(pos)]; ok {
		msg := fmt.Sprintf(fmtStr, args...)
		index := slices.IndexFunc(fd.wants, func(want string) bool {
			return strings.Contains(msg, want)
		})
		if index != -1 {
			fd.wants = slices.Delete(fd.wants, index, index+1)
			return
		}
	}
	if _, ok := pc.exemptions[pc.positionKey(pos)]; ok {
		return // Ignored, not counted.
	}
	if !enableWrappers && !pos.IsValid() {
		return // Ignored, implicit.
	}
	pc.pass.Reportf(pos, fmtStr, args...)
}

// checkFailure checks for the expected failure counts.
func (pc *passContext) checkFailures() {
	for _, fd := range pc.failures {
		wildcards := 0
		for _, want := range fd.wants {
			if want == "" {
				wildcards++
				continue
			}
			pc.pass.Reportf(fd.pos, "missing expected failure %q", want)
		}
		if wildcards != 0 {
			pc.pass.Reportf(fd.pos, "missing %d expected failures", wildcards)
		}
	}
}

// extractAnnotations calls the function in fns for the name of each
// annotation, with its argument.
func (pc *passContext) extractAnnotations(anns []annotation, fns map[string]func(p string)) {
	for _, an := range anns {
		if fn, ok := fns[an.name]; ok {
			fn(an.arg)
		}
	}
}

// extractLineFailures extracts all line-based exceptions.
//
// Note that this applies only to individual line exemptions, and does not
// consider function-wide exemptions, or specific field exemptions, which are
// extracted separately as part of the saved facts for those objects.
func (pc *passContext) extractLineFailures() {
	anns := []annotation{}
	for _, f := range pc.pass.Files {
		anns = append(anns, oldAnnotations(f.Comments...)...)
	}
	for d := range pc.directives.All() {
		anns = append(anns, newAnnotation(d))
	}
	for _, an := range anns {
		pos := an.pos
		pc.extractAnnotations([]annotation{an}, map[string]func(string){
			"fail":   func(p string) { pc.addFailures(pos, p) },
			"ignore": func(string) { pc.addExemption(pos) },
			"force":  func(string) { pc.addForce(pos) },
		})
	}
}
