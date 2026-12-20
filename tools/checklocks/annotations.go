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

// directiveNames are the names of checklocks directives, which are
// written "//checklocks:name args", for example "//checklocks:guard mu".
var directiveNames = []string{
	"guard",
	"read",
	"readany",
	"acquire",
	"acquireread",
	"release",
	"releaseread",
	"exclude",
	"excludewrite",
	"ignore",
	"force",
	"fail",
	"alias",
	"atomic",
}

// An annotation is a checklocks directive.
type annotation struct {
	name string
	arg  string
	pos  token.Pos // of the directive
	dir  *ast.Directive
}

// newAnnotation converts a directive to an annotation.
func newAnnotation(d ast.Directive) annotation {
	return annotation{name: d.Name, arg: d.Args, pos: d.Slash, dir: &d}
}

// annotations returns the annotations associated with the nodes.
func (pc *passContext) annotations(nodes ...ast.Node) []annotation {
	var anns []annotation
	for _, n := range nodes {
		for _, d := range pc.directives.ForNode(n) {
			anns = append(anns, newAnnotation(d))
		}
	}
	return anns
}

// checkDirectives reports malformed, misplaced and unknown directives.
func (pc *passContext) checkDirectives() {
	for _, err := range pc.directives.Errors() {
		pc.pass.Report(analysis.Diagnostic{Pos: err.Pos, End: err.End, Message: err.Msg})
	}
	for d := range pc.directives.All() {
		if !slices.Contains(directiveNames, d.Name) {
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

// addFailures adds an expected failure. The argument is a list of
// substrings of the expected messages, separated by "|". An empty
// argument expects any one failure.
func (pc *passContext) addFailures(pos token.Pos, s string) {
	pc.failures[pc.positionKey(pos)] = &failData{
		pos:   pos,
		wants: strings.Split(s, "|"),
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
// annotation.
func (pc *passContext) extractAnnotations(anns []annotation, fns map[string]func(an annotation)) {
	for _, an := range anns {
		if fn, ok := fns[an.name]; ok {
			fn(an)
		}
	}
}

// extractLineFailures extracts all line-based exceptions.
//
// Note that this applies only to individual line exemptions, and does not
// consider function-wide exemptions, or specific field exemptions, which are
// extracted separately as part of the saved facts for those objects.
func (pc *passContext) extractLineFailures() {
	for d := range pc.directives.All() {
		pos := d.Slash
		switch d.Name {
		case "fail":
			pc.addFailures(pos, d.Args)
		case "ignore":
			pc.addExemption(pos)
		case "force":
			pc.addForce(pos)
		}
	}
}
