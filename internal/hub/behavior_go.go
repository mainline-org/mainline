package hub

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/token"
	"path"
	"sort"
	"strings"
)

type commandEntry struct{ dir, name, summary, source, method, factory string }
type fieldWrite struct{ field, ref string }
type codeSite struct{ source, condition, sentinel string }
type statusPair struct{ dir, name, field, empty, filled, ref string }
type statusLiteral struct{ typ, name, source string }

type stateMachine struct {
	Name        string            `json:"name"`
	Flow        string            `json:"flow,omitempty"`
	Origin      string            `json:"origin"`
	Transitions []stateTransition `json:"transitions"`
}

type stateTransition struct {
	From     string   `json:"from"`
	To       string   `json:"to"`
	When     string   `json:"when"`
	Evidence []string `json:"evidence"`
}

// Only associate a Cobra command with a same-named method actually called by
// its handler. Cross-package resolution additionally requires a unique method.
func (s *systemScan) scanEntries(dir string, file *ast.File, imports map[string]string, fset *token.FileSet, ref func(token.Pos) string) {
	for _, decl := range file.Decls {
		if group, ok := decl.(*ast.GenDecl); ok && group.Tok == token.CONST {
			for _, spec := range group.Specs {
				v, ok := spec.(*ast.ValueSpec)
				if ok && len(v.Names) == 1 && len(v.Values) == 1 {
					s.constants[dir+":"+v.Names[0].Name] = literalString(v.Values[0])
				}
			}
		}
	}
	var parents []ast.Node
	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil {
			parents = parents[:len(parents)-1]
			return false
		}
		parents = append(parents, n)
		switch x := n.(type) {
		case *ast.FuncDecl:
			if x.Recv == nil && x.Type.Results != nil && len(x.Type.Results.List) > 0 {
				result := x.Type.Results.List[0].Type
				if ptr, ok := result.(*ast.StarExpr); ok {
					result = ptr.X
				}
				switch t := result.(type) {
				case *ast.Ident:
					s.factories[dir+":"+x.Name.Name] = t.Name
				case *ast.SelectorExpr:
					s.factories[dir+":"+x.Name.Name] = t.Sel.Name
				}
			}
		case *ast.ReturnStmt:
			if size := len(x.Results); size > 0 {
				if id, ok := x.Results[size-1].(*ast.Ident); ok && strings.HasPrefix(id.Name, "err") && len(id.Name) > 3 {
					key := dir + ":" + id.Name
					site := codeSite{source: ref(x.Pos()), condition: branchCondition(parents, fset, x.Pos())}
					s.errorReturns[key] = append(s.errorReturns[key], site)
				}
			}
		case *ast.BasicLit:
			value := literalString(x)
			if value != "" && codeWord.FindString(value) == value {
				key := dir + ":" + value
				s.errorCodes[key] = append(s.errorCodes[key], codeSite{
					source: ref(x.Pos()), condition: branchCondition(parents, fset, x.Pos()),
					sentinel: errorSentinel(parents, imports, x.Pos()),
				})
			}
		case *ast.CompositeLit:
			typ, ok := x.Type.(*ast.SelectorExpr)
			if !ok || typ.Sel.Name != "Command" {
				return true
			}
			pkg, ok := typ.X.(*ast.Ident)
			if !ok || imports[pkg.Name] != "github.com/spf13/cobra" {
				return true
			}
			var handler *ast.FuncLit
			entry := commandEntry{dir: dir, source: ref(x.Pos())}
			for _, v := range x.Elts {
				pair, ok := v.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				switch {
				case isIdent(pair.Key, "Use"):
					entry.name, _, _ = strings.Cut(literalString(pair.Value), " ")
				case isIdent(pair.Key, "Short"):
					entry.summary = literalString(pair.Value)
				case isIdent(pair.Key, "Run"), isIdent(pair.Key, "RunE"):
					handler, _ = pair.Value.(*ast.FuncLit)
				}
			}
			if entry.name == "" || handler == nil {
				return true
			}
			locals := make(map[string]string)
			ast.Inspect(handler.Body, func(n ast.Node) bool {
				if a, ok := n.(*ast.AssignStmt); ok && len(a.Lhs) > 0 && len(a.Rhs) == 1 {
					if id, ok := a.Lhs[0].(*ast.Ident); ok {
						if call, ok := a.Rhs[0].(*ast.CallExpr); ok {
							if factory, ok := call.Fun.(*ast.Ident); ok {
								locals[id.Name] = dir + ":" + factory.Name
							}
						}
					}
				}
				if call, ok := n.(*ast.CallExpr); ok {
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok && strings.EqualFold(sel.Sel.Name, strings.ReplaceAll(entry.name, "-", "")) {
						if id, ok := sel.X.(*ast.Ident); ok && imports[id.Name] == "" {
							entry.factory = locals[id.Name]
							entry.method = sel.Sel.Name
						}
					}
				}
				return true
			})
			if entry.method != "" {
				s.commands = append(s.commands, entry)
			}
		}
		return true
	})
}

// Only follow a direct case errors.Is(err, sentinel) mapping. A negated
// check or multiple possible causes must not be displayed as one reason.
func errorSentinel(parents []ast.Node, imports map[string]string, pos token.Pos) string {
	for i := len(parents) - 1; i >= 0; i-- {
		switch n := parents[i].(type) {
		case *ast.FuncLit, *ast.IfStmt:
			return ""
		case *ast.CaseClause:
			if len(n.List) != 1 || pos <= n.Colon {
				return ""
			}
			call, ok := n.List[0].(*ast.CallExpr)
			if !ok || !sdkCall(call, imports, "errors", "Is") || len(call.Args) != 2 {
				return ""
			}
			if id, ok := call.Args[1].(*ast.Ident); ok {
				return id.Name
			}
			return ""
		}
	}
	return ""
}

func (s *systemScan) commandFlows() []architectureFlow {
	var flows []architectureFlow
	methods := map[string][]flowFunction{}
	for _, functions := range s.flowFacts {
		for _, fn := range functions {
			if fn.receiverType != "" {
				methods[fn.name] = append(methods[fn.name], fn)
			}
		}
	}
	counts := map[string]int{}
	for _, cmd := range s.commands {
		counts[cmd.dir+":"+cmd.name]++
	}
	for _, cmd := range s.commands {
		var targets []flowFunction
		for _, candidate := range methods[cmd.method] {
			if required := s.factories[cmd.factory]; required == "" || required == candidate.receiverType {
				targets = append(targets, candidate)
			}
		}
		if len(targets) != 1 || counts[cmd.dir+":"+cmd.name] != 1 {
			continue
		}
		target := targets[0]
		flow := architectureFlow{ID: cmd.dir + ":cli:" + cmd.name, Name: cmd.name, Origin: "inferred", Route: "CLI " + cmd.name, Summary: cmd.summary,
			Steps: []architectureFlowStep{messageStep("Shell", "CLI", "CLI · "+cmd.name, cmd.source), messageStep("CLI", target.receiverType, target.receiverType+"."+target.name, target.source)}}
		flow.Steps = append(flow.Steps, target.methodCalls...)
		file, _ := architectureReference(target.source)
		flow.Tests = s.relatedTests(path.Dir(file), flow, target.name)
		flows = append(flows, flow)
	}
	return flows
}

// Track direct receiver calls in source order, with the conditions which
// enclose the call. A call in an if initializer precedes its own condition.
func (s *systemScan) observeBehavior(dir string, fn *ast.FuncDecl, facts *flowFunction, receiver string, fset *token.FileSet, ref func(token.Pos) string) {
	if pair, ok := inferStatus(fn); ok {
		pair.dir, pair.ref = dir, ref(fn.Pos())
		s.statuses = append(s.statuses, pair)
	}
	if receiver == "" {
		return
	}
	var parents []ast.Node
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if n == nil {
			parents = parents[:len(parents)-1]
			return false
		}
		if _, nested := n.(*ast.FuncLit); nested {
			return false
		}
		parents = append(parents, n)
		switch v := n.(type) {
		case *ast.AssignStmt:
			for i, lhs := range v.Lhs {
				field, ok := lhs.(*ast.SelectorExpr)
				if !ok || !isIdent(field.X, receiver) || i >= len(v.Rhs) {
					continue
				}
				if ptr, ok := v.Rhs[i].(*ast.UnaryExpr); ok && ptr.Op == token.AND {
					facts.writes = append(facts.writes, fieldWrite{field.Sel.Name, ref(lhs.Pos())})
				}
			}
		case *ast.CallExpr:
			sel, ok := v.Fun.(*ast.SelectorExpr)
			if !ok {
				break
			}
			base := sel.X
			dest := facts.receiverType
			if nested, ok := base.(*ast.SelectorExpr); ok {
				dest = nested.Sel.Name
				base = nested.X
			}
			if !isIdent(base, receiver) {
				break
			}
			step := messageStep(facts.receiverType, dest, sel.Sel.Name, ref(v.Pos()))
			step.When = branchCondition(parents, fset, n.Pos())
			facts.methodCalls = append(facts.methodCalls, step)
		}
		return true
	})
}

// Retain the input to a branch (e.g. the read that yielded err) and
// distinguish switch tags from predicates in expressionless switches.
func branchCondition(parents []ast.Node, fset *token.FileSet, pos token.Pos) string {
	render := func(n ast.Node) string {
		var buf bytes.Buffer
		if err := format.Node(&buf, fset, n); err != nil || buf.Len() > 180 {
			return ""
		}
		return buf.String()
	}
	var guards []string
	var tag string
	for _, parent := range parents {
		switch branch := parent.(type) {
		case *ast.FuncLit:
			guards, tag = nil, ""
		case *ast.IfStmt:
			if pos < branch.Body.Pos() {
				continue
			}
			cond := render(branch.Cond)
			if cond == "" {
				return ""
			}
			if pos > branch.Body.End() {
				cond = "!(" + cond + ")"
			}
			if branch.Init != nil {
				if init := render(branch.Init); init != "" {
					cond = init + "; " + cond
				}
			}
			guards = append(guards, cond)
		case *ast.SwitchStmt:
			tag = ""
			if branch.Tag != nil {
				tag = render(branch.Tag)
			}
		case *ast.CaseClause:
			if pos > branch.Colon && len(branch.List) == 1 {
				cond := render(branch.List[0])
				if cond == "" {
					return ""
				}
				if tag != "" {
					cond = tag + " == " + cond
				}
				guards = append(guards, cond)
			}
		}
	}
	if len(guards) > 1 {
		return "(" + strings.Join(guards, ") && (") + ")"
	}
	return strings.Join(guards, "")
}

// A two-valued status projection plus a corresponding pointer write is a
// possible transition, not proof of a complete state machine.
func inferStatus(fn *ast.FuncDecl) (statusPair, bool) {
	var pair statusPair
	if !strings.HasSuffix(strings.ToLower(fn.Name.Name), "status") || len(fn.Body.List) != 2 || len(fn.Type.Params.List) != 1 {
		return pair, false
	}
	branch, ok := fn.Body.List[0].(*ast.IfStmt)
	if !ok || len(branch.Body.List) != 1 || branch.Else != nil {
		return pair, false
	}
	cond, ok := branch.Cond.(*ast.BinaryExpr)
	if !ok || (cond.Op != token.EQL && cond.Op != token.NEQ) || !isIdent(cond.Y, "nil") {
		return pair, false
	}
	field, ok := cond.X.(*ast.Ident)
	if !ok || len(fn.Type.Params.List[0].Names) != 1 || fn.Type.Params.List[0].Names[0].Name != field.Name {
		return pair, false
	}
	returned := func(stmt ast.Stmt) string {
		if ret, ok := stmt.(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
			return literalString(ret.Results[0])
		}
		return ""
	}
	pair.name, pair.field = fn.Name.Name, field.Name
	pair.filled, pair.empty = returned(branch.Body.List[0]), returned(fn.Body.List[1])
	if cond.Op == token.EQL {
		pair.empty, pair.filled = pair.filled, pair.empty
	}
	return pair, pair.empty != "" && pair.filled != "" && pair.empty != pair.filled
}

func (s *systemScan) stateMachines(flows ...architectureFlow) []stateMachine {
	var states []stateMachine
	for _, pair := range s.statuses {
		m := stateMachine{Name: pair.dir + "/" + pair.name, Origin: "inferred"}
		for _, fn := range s.flowFacts[pair.dir] {
			for _, write := range fn.writes {
				if !strings.EqualFold(pair.field, write.field) {
					continue
				}
				m.Transitions = append(m.Transitions, stateTransition{From: pair.empty, To: pair.filled, When: fn.receiverType + "." + fn.name + " · " + write.field, Evidence: []string{pair.ref, write.ref}})
			}
		}
		if len(m.Transitions) > 0 {
			states = append(states, m)
		}
	}
	// A pending result is a read-time projection. Infer possible outcomes
	// only if the endpoint documents them and the same result type has
	// matching Status initializers in this package.
	writes := map[string]map[string][]string{}
	for dir, funcs := range s.flowFacts {
		for _, fn := range funcs {
			for _, lit := range fn.statuses {
				typ := dir + "/" + lit.typ
				if writes[typ] == nil {
					writes[typ] = map[string][]string{}
				}
				value := s.constants[dir+":"+lit.name]
				writes[typ][value] = addEvidence(writes[typ][value], lit.source)
			}
		}
	}
	for _, flow := range flows {
		sites := writes[flow.pendingType]
		if len(sites["PENDING"]) == 0 {
			continue
		}
		m := stateMachine{Name: flow.ID, Flow: flow.ID, Origin: "inferred"}
		var start []string
		for _, out := range flow.Outcomes {
			status := outcomeStatus.FindString(out.Label)
			switch status {
			case "PENDING":
				start = append([]string(nil), out.Evidence...)
				start = append(start, sites[status]...)
			case "APPLIED", "REJECTED", "FAILED", "COMPLETED":
				if len(start) > 0 && len(sites[status]) > 0 {
					refs := append([]string(nil), start...)
					refs = append(refs, out.Evidence...)
					if len(sites[status]) == 1 {
						refs = append(refs, sites[status][0])
					}
					m.Transitions = append(m.Transitions, stateTransition{From: "PENDING", To: status, When: out.Label, Evidence: refs})
				}
			}
		}
		if len(m.Transitions) > 0 {
			states = append(states, m)
		}
	}
	sort.Slice(states, func(i, j int) bool { return states[i].Name < states[j].Name })
	return states
}
