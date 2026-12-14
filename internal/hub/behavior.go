package hub

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// These are source references, never assertions that a test was executed.
type flowTest struct {
	Name     string `json:"name"`
	Evidence string `json:"evidence"`
	Match    string `json:"match"`
}

type testReferences struct {
	name, source string
	names        map[string]bool
}

func flowStep(label, ref string) architectureFlowStep {
	return architectureFlowStep{Label: label, Evidence: []string{ref}}
}

var codeWord = regexp.MustCompile(`\b[A-Z][A-Z0-9]*(_[A-Z0-9]+)+\b`)
var outcomeStatus = regexp.MustCompile(`\b([1-5][0-9]{2}|REJECTED|PENDING|APPLIED|FAILED|COMPLETED|CLOSED|OPEN)\b`)

// Keep the documented sentence intact so a negation, amount or status is
// never guessed from a literal. Endpoint comments are not runtime traces.
func endpointContract(doc *ast.CommentGroup, evidence func(token.Pos) string) (string, []architectureFlowStep) {
	var summary, pending, ref string
	var outcomes []architectureFlowStep
	flush := func() {
		if pending == "" {
			return
		}
		if summary == "" {
			summary = pending
		}
		if outcomeStatus.MatchString(pending) || codeWord.MatchString(pending) {
			outcomes = append(outcomes, flowStep(pending, ref))
		}
		pending = ""
	}
	for _, comment := range doc.List {
		text := strings.TrimSpace(strings.TrimPrefix(comment.Text, "//"))
		if text == "" || strings.HasPrefix(text, "encore:") {
			flush()
			continue
		}
		for text != "" {
			part, tail, more := strings.Cut(text, ". ")
			if pending == "" {
				ref = evidence(comment.Pos())
			} else {
				pending += " "
			}
			pending += part
			if more {
				pending += "."
			}
			if strings.HasSuffix(pending, ".") {
				flush()
			}
			text = strings.TrimSpace(tail)
		}
	}
	flush()
	return summary, outcomes
}

func (s *systemScan) linkOutcomes(dir string, documented []architectureFlowStep) []architectureFlowStep {
	documented = append([]architectureFlowStep(nil), documented...)
	for i, outcome := range documented {
		documented[i].Evidence = append([]string(nil), outcome.Evidence...)
		codes := codeWord.FindAllString(outcome.Label, -1)
		for _, code := range codes {
			sites := s.errorCodes[dir+":"+code]
			for _, site := range sites {
				documented[i].Evidence = addEvidence(documented[i].Evidence, site.source)
			}
			if len(codes) == 1 && len(sites) == 1 {
				documented[i].When = sites[0].condition
				causes := s.errorReturns[dir+":"+sites[0].sentinel]
				if len(causes) == 1 && causes[0].condition != "" {
					documented[i].When = causes[0].condition
					documented[i].Evidence = addEvidence(documented[i].Evidence, causes[0].source)
				}
			}
		}
	}
	return documented
}

func literalString(expr ast.Expr) string {
	if v, ok := expr.(*ast.BasicLit); ok && v.Kind == token.STRING {
		text, _ := strconv.Unquote(v.Value)
		return text
	}
	return ""
}

func (s *systemScan) scanTests(filename string, body []byte) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, body, parser.SkipObjectResolution)
	if err != nil {
		return
	}
	dir := path.Dir(filename)
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || fn.Recv != nil || !(strings.HasPrefix(fn.Name.Name, "Test") || strings.HasPrefix(fn.Name.Name, "Fuzz")) {
			continue
		}
		test := testReferences{name: fn.Name.Name, source: filename + ":" + strconv.Itoa(fset.PositionFor(fn.Pos(), false).Line), names: make(map[string]bool)}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if strings.HasPrefix(x.Name, "err") && len(x.Name) > 3 {
					test.names[x.Name] = true
				}
			case *ast.CallExpr:
				switch name := x.Fun.(type) {
				case *ast.SelectorExpr:
					test.names[name.Sel.Name] = true
				case *ast.Ident:
					test.names[name.Name] = true
				}
			case *ast.BasicLit:
				for _, code := range codeWord.FindAllString(literalString(x), -1) {
					test.names[code] = true
				}
			}
			return true
		})
		s.tests[dir] = append(s.tests[dir], test)
	}
}

func (s *systemScan) relatedTests(dir string, flow architectureFlow, symbol string) []flowTest {
	var keys []string
	for _, outcome := range flow.Outcomes {
		for _, code := range codeWord.FindAllString(outcome.Label, -1) {
			keys = append(keys, code)
			if sites := s.errorCodes[dir+":"+code]; len(sites) == 1 && sites[0].sentinel != "" {
				keys = append(keys, sites[0].sentinel)
			}
		}
	}
	keys = append(keys, symbol)
	var matches []flowTest
	for _, test := range s.tests[dir] {
		for _, key := range keys {
			if test.names[key] {
				matches = append(matches, flowTest{Name: test.name, Evidence: test.source, Match: key})
				break
			}
		}
	}
	rank := func(test flowTest) int {
		if test.Match != symbol {
			return 0
		}
		if strings.Contains(strings.ToLower(test.Name), strings.ToLower(symbol)) {
			return 1
		}
		return 2
	}
	sort.SliceStable(matches, func(i, j int) bool { return rank(matches[i]) < rank(matches[j]) })
	return matches
}
