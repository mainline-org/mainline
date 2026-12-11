package hub

import (
	"go/ast"
	"go/token"
	"sort"
	"strconv"
	"strings"
)

type architectureFlow struct {
	ID    string                 `json:"id"`
	Name  string                 `json:"name"`
	Route string                 `json:"route"`
	Steps []architectureFlowStep `json:"steps"`
}

type architectureFlowStep struct {
	Label    string   `json:"label"`
	Evidence []string `json:"evidence"`
}

type flowFunction struct {
	name, source, route    string
	calls                  []string
	sends                  map[string][]flowSend
	receives               map[string][]string
	closedAt, closeCommand string
	closeFields            map[string]bool
}

type flowSend struct {
	source, requiredField string
}

func newFlowFunction(fn *ast.FuncDecl, evidence func(token.Pos) string) flowFunction {
	fact := flowFunction{name: fn.Name.Name, source: evidence(fn.Pos())}
	if hasDirective(fn.Doc, "//encore:api") {
		for _, line := range fn.Doc.List {
			if strings.HasPrefix(line.Text, "//encore:api ") {
				fact.route = strings.TrimPrefix(line.Text, "//encore:api ")
				break
			}
		}
	}
	return fact
}

func (f *flowFunction) observeCall(call *ast.CallExpr, aliases map[string]string, evidence func(token.Pos) string) {
	ast.Inspect(call, func(node ast.Node) bool {
		value, ok := node.(*ast.CompositeLit)
		if ok {
			fields := make(map[string]bool)
			for _, entry := range value.Elts {
				pair, ok := entry.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				if field, ok := pair.Key.(*ast.Ident); ok {
					fields[field.Name] = true
				}
				if isIdent(pair.Key, "Close") && isIdent(pair.Value, "true") {
					f.closeCommand, f.closeFields = evidence(pair.Pos()), fields
				}
			}
		}
		return true
	})
	var method string
	switch fn := call.Fun.(type) {
	case *ast.SelectorExpr:
		method = fn.Sel.Name
	case *ast.Ident:
		method = fn.Name
	}
	if method != "" {
		f.calls = addEvidence(f.calls, method)
	}
	if sdkCall(call, aliases, "go.temporal.io/sdk/workflow", "GetSignalChannel") && len(call.Args) >= 2 {
		name := signalName(call.Args[1])
		if name != "" {
			if f.receives == nil {
				f.receives = make(map[string][]string)
			}
			f.receives[name] = addEvidence(f.receives[name], evidence(call.Pos()))
		}
	}
}

func (f *flowFunction) addSignal(name, source, requiredField string) {
	if name == "" {
		return
	}
	if f.sends == nil {
		f.sends = make(map[string][]flowSend)
	}
	f.sends[name] = append(f.sends[name], flowSend{source, requiredField})
}

func (f *flowFunction) observeClose(branch *ast.IfStmt, evidence func(token.Pos) string) {
	condition, ok := branch.Cond.(*ast.SelectorExpr)
	if !ok || condition.Sel.Name != "Close" {
		return
	}
	ast.Inspect(branch.Body, func(node ast.Node) bool {
		if assignment, ok := node.(*ast.AssignStmt); ok {
			for _, lhs := range assignment.Lhs {
				if field, ok := lhs.(*ast.SelectorExpr); ok && field.Sel.Name == "ClosedAt" {
					f.closedAt = evidence(field.Pos())
				}
			}
		}
		return true
	})
}

func isIdent(expr ast.Expr, name string) bool {
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == name
}

func signalName(expr ast.Expr) string {
	switch val := expr.(type) {
	case *ast.Ident:
		return val.Name
	case *ast.BasicLit:
		if val.Kind == token.STRING {
			name, _ := strconv.Unquote(val.Value)
			return name
		}
	}
	return ""
}

type temporalSignal struct {
	name         string
	requestID    bool
	requestField *ast.SelectorExpr
}

func workflowServiceSignal(call *ast.CallExpr, receiver string, fields map[string]bool) (temporalSignal, bool) {
	var signal temporalSignal
	method, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "SignalWorkflowExecution" {
		return signal, false
	}
	access, ok := method.X.(*ast.CallExpr)
	if !ok {
		return signal, false
	}
	service, ok := access.Fun.(*ast.SelectorExpr)
	if !ok || service.Sel.Name != "WorkflowService" {
		return signal, false
	}
	client, ok := service.X.(*ast.SelectorExpr)
	if !ok || !isIdent(client.X, receiver) || !fields[client.Sel.Name] {
		return signal, false
	}
	for _, arg := range call.Args {
		unary, ok := arg.(*ast.UnaryExpr)
		if !ok || unary.Op != token.AND {
			continue
		}
		request, ok := unary.X.(*ast.CompositeLit)
		if !ok {
			continue
		}
		for _, entry := range request.Elts {
			pair, ok := entry.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			if isIdent(pair.Key, "SignalName") {
				signal.name = signalName(pair.Value)
			}
			if isIdent(pair.Key, "RequestId") {
				signal.requestID = true
				signal.requestField, _ = pair.Value.(*ast.SelectorExpr)
			}
		}
	}
	return signal, true
}

// An early return for an empty field gives the following RPC a
// precondition that can be matched against a literal close command.
func nonemptySignalField(body *ast.BlockStmt, call *ast.CallExpr, field *ast.SelectorExpr) string {
	if field == nil {
		return ""
	}
	owner, ok := field.X.(*ast.Ident)
	if !ok {
		return ""
	}
	for _, stmt := range body.List {
		if stmt.Pos() >= call.Pos() {
			break
		}
		branch, ok := stmt.(*ast.IfStmt)
		if !ok || branch.Else != nil || len(branch.Body.List) == 0 {
			continue
		}
		condition, ok := branch.Cond.(*ast.BinaryExpr)
		if !ok || condition.Op != token.EQL {
			continue
		}
		check, ok := condition.X.(*ast.SelectorExpr)
		if !ok || check.Sel.Name != field.Sel.Name || !isIdent(check.X, owner.Name) {
			continue
		}
		literal, ok := condition.Y.(*ast.BasicLit)
		_, returns := branch.Body.List[len(branch.Body.List)-1].(*ast.ReturnStmt)
		if ok && literal.Value == `""` && returns {
			return field.Sel.Name
		}
	}
	return ""
}

// Source patterns are joined within a single package. Ambiguous method
// names are omitted, and these inferred flows describe possible paths.
func (s *systemScan) flows() []architectureFlow {
	var flows []architectureFlow
	for dir, facts := range s.flowFacts {
		byName := make(map[string][]flowFunction)
		for _, fn := range facts {
			byName[fn.name] = append(byName[fn.name], fn)
		}
		for _, endpoint := range facts {
			if endpoint.route == "" || len(byName[endpoint.name]) != 1 {
				continue
			}
			sends := make(map[string][]flowSend)
			closeCommand := ""
			var closeFields map[string]bool
			for _, fn := range reachableFlowFunctions(endpoint, byName) {
				if fn.closeCommand != "" {
					closeCommand = fn.closeCommand
					closeFields = fn.closeFields
				}
				for name, sources := range fn.sends {
					sends[name] = append(sends[name], sources...)
				}
			}
			for _, workflow := range facts {
				if _, registered := s.nodes[dir+":workflow:"+workflow.name]; !registered {
					continue
				}
				for name, receive := range workflow.receives {
					var sources []string
					for _, send := range sends[name] {
						if closeFields == nil || send.requiredField == "" || closeFields[send.requiredField] {
							sources = addEvidence(sources, send.source)
						}
					}
					if len(sources) == 0 {
						continue
					}
					steps := []architectureFlowStep{{"Accept HTTP request", []string{endpoint.source}}}
					if closeCommand != "" {
						steps = append(steps, architectureFlowStep{"Create close command", []string{closeCommand}})
					}
					steps = append(steps, architectureFlowStep{"Send Temporal Signal", sources},
						architectureFlowStep{"Receive Signal in " + workflow.name, receive})
					if closeCommand != "" {
						for _, fn := range reachableFlowFunctions(workflow, byName) {
							if fn.closedAt != "" {
								steps = append(steps, architectureFlowStep{"Freeze bill by recording closure", []string{fn.closedAt}})
								break
							}
						}
					}
					flows = append(flows, architectureFlow{
						ID:   dir + ":" + endpoint.name + ":" + workflow.name + ":" + name,
						Name: endpoint.name, Route: endpoint.route, Steps: steps,
					})
				}
			}
		}
	}
	sort.Slice(flows, func(i, j int) bool { return flows[i].ID < flows[j].ID })
	return flows
}

func reachableFlowFunctions(start flowFunction, byName map[string][]flowFunction) []flowFunction {
	queue := []flowFunction{start}
	seen := map[string]bool{start.name: true}
	for i := 0; i < len(queue); i++ {
		for _, name := range queue[i].calls {
			if !seen[name] && len(byName[name]) == 1 {
				seen[name] = true
				queue = append(queue, byName[name][0])
			}
		}
	}
	return queue
}
