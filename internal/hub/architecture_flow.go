package hub

import (
	"go/ast"
	"go/token"
	"path"
	"sort"
	"strconv"
	"strings"
)

type architectureFlow struct {
	pendingType string
	Scenarios   []flowScenario         `json:"scenarios,omitempty"`
	Executable  string                 `json:"executable,omitempty"`
	Branches    bool                   `json:"branches,omitempty"`
	Partial     bool                   `json:"partial,omitempty"`
	ID          string                 `json:"id"`
	Name        string                 `json:"name"`
	Route       string                 `json:"route"`
	Steps       []architectureFlowStep `json:"steps"`
	Origin      string                 `json:"origin"`
	Summary     string                 `json:"summary,omitempty"`
	Outcomes    []architectureFlowStep `json:"outcomes,omitempty"`
	Tests       []flowTest             `json:"tests,omitempty"`
	Components  []string               `json:"components,omitempty"`
	FollowUps   []string               `json:"follow_up_flows,omitempty"`
	Intent      string                 `json:"intent,omitempty"`
}

type architectureFlowStep struct {
	Label    string   `json:"label"`
	Argument string   `json:"argument,omitempty"`
	From     string   `json:"from,omitempty"`
	To       string   `json:"to,omitempty"`
	When     string   `json:"when,omitempty"`
	Evidence []string `json:"evidence"`
}

func messageStep(from, to, label, source string) architectureFlowStep {
	return architectureFlowStep{From: from, To: to, Label: label, Evidence: []string{source}}
}

type flowFunction struct {
	name, source, route               string
	summary, receiverType             string
	outcomes, operations, methodCalls []architectureFlowStep
	writes                            []fieldWrite
	statuses                          []statusLiteral
	calls                             []string
	sends                             map[string][]flowSend
	receives                          map[string][]string
	closedAt, closeCommand            string
	closeFields                       map[string]bool
}

type flowSend struct {
	source, requiredField string
}

func newFlowFunction(fn *ast.FuncDecl, evidence func(token.Pos) string) flowFunction {
	fact := flowFunction{name: fn.Name.Name, source: evidence(fn.Pos())}
	if hasDirective(fn.Doc, "//encore:api") {
		fact.summary, fact.outcomes = endpointContract(fn.Doc, evidence)
		for _, line := range fn.Doc.List {
			if strings.HasPrefix(line.Text, "//encore:api ") || strings.HasPrefix(line.Text, "//encore:api\t") {
				fact.route = strings.TrimSpace(strings.TrimPrefix(line.Text, "//encore:api"))
				break
			}
		}
	}
	return fact
}

func (f *flowFunction) observeCommand(value *ast.CompositeLit, evidence func(token.Pos) string) {
	fields := make(map[string]bool)
	for _, entry := range value.Elts {
		pair, ok := entry.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if field, ok := pair.Key.(*ast.Ident); ok {
			fields[field.Name] = true
		}
		if typ, ok := value.Type.(*ast.Ident); ok && isIdent(pair.Key, "Status") {
			if id, ok := pair.Value.(*ast.Ident); ok {
				f.statuses = append(f.statuses, statusLiteral{typ.Name, id.Name, evidence(pair.Pos())})
			}
		}
		if isIdent(pair.Key, "Close") && isIdent(pair.Value, "true") {
			f.closeCommand, f.closeFields = evidence(pair.Pos()), fields
		}
	}
}

func (f *flowFunction) observeCall(call *ast.CallExpr, aliases map[string]string, evidence func(token.Pos) string) {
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
			reachable := reachableFlowFunctions(endpoint, byName)
			var pendingTypes []string
			for _, fn := range reachable {
				for _, lit := range fn.statuses {
					if s.constants[dir+":"+lit.name] == "PENDING" {
						pendingTypes = addEvidence(pendingTypes, dir+"/"+lit.typ)
					}
				}
				if fn.closeCommand != "" {
					closeCommand = fn.closeCommand
					closeFields = fn.closeFields
				}
				for name, sources := range fn.sends {
					sends[name] = append(sends[name], sources...)
				}
			}
			start := len(flows)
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
					steps := []architectureFlowStep{messageStep("HTTP", "API", "Accept HTTP request", endpoint.source)}
					if closeCommand != "" {
						steps = append(steps, messageStep("API", "Client", "Create close command", closeCommand))
					}
					steps = append(steps, architectureFlowStep{From: "Client", To: "Temporal", Label: "Send Temporal Signal", Evidence: sources},
						architectureFlowStep{From: "Temporal", To: workflow.name, Label: "Receive Signal in " + workflow.name, Evidence: receive})
					if closeCommand != "" {
						for _, fn := range reachableFlowFunctions(workflow, byName) {
							closedAt := fn.closedAt
							for _, write := range fn.writes {
								if write.field == "ClosedAt" {
									closedAt = write.ref
								}
							}
							if closedAt != "" {
								steps = append(steps, architectureFlowStep{From: workflow.name, To: workflow.name, Label: "Freeze bill by recording closure", When: "closure accepted", Evidence: []string{closedAt}})
								break
							}
						}
					}
					flows = append(flows, architectureFlow{
						ID:   dir + ":" + endpoint.name + ":" + workflow.name + ":" + name,
						Name: endpoint.name, Route: endpoint.route, Steps: steps,
						Components: []string{dir + ":encore-api", dir + ":temporal-client", temporalServer, dir + ":workflow:" + workflow.name},
					})
				}
			}
			if len(flows) == start {
				flow := architectureFlow{ID: dir + ":" + endpoint.name, Name: endpoint.name, Route: endpoint.route,
					Components: []string{dir + ":encore-api"}, Steps: []architectureFlowStep{messageStep("HTTP", "API", "Accept HTTP request", endpoint.source)}}
				for _, fn := range reachable {
					flow.Steps = append(flow.Steps, fn.operations...)
				}
				if len(flow.Steps) > 1 {
					flow.Components = append(flow.Components, dir+":temporal-client", temporalServer)
				}
				flows = append(flows, flow)
			}
			for i := start; i < len(flows); i++ {
				flow := &flows[i]
				flow.Origin, flow.Summary = "inferred", endpoint.summary
				if len(pendingTypes) == 1 {
					flow.pendingType = pendingTypes[0]
				}
				flow.Outcomes = s.linkOutcomes(dir, endpoint.outcomes)
				flow.Tests = s.relatedTests(dir, *flow, endpoint.name)
			}
		}
	}
	flows = append(flows, s.commandFlows()...)
	sort.Slice(flows, func(i, j int) bool { return flows[i].ID < flows[j].ID })
	for i, flow := range flows {
		method, route, _ := strings.Cut(flow.signature(), " ")
		if (method != "POST" && method != "PUT") || route == "" {
			continue
		}
		for _, other := range flows {
			get, poll, _ := strings.Cut(other.signature(), " ")
			if get != "GET" {
				continue
			}
			// A related read may expose the created resource or its parent.
			// Route shape is a navigation hint, never proof of a redirect.
			child := strings.HasPrefix(path.Base(poll), ":") && path.Dir(poll) == route
			resource := poll == route || (path.Dir(route) == poll && strings.HasPrefix(path.Base(poll), ":"))
			if (method == "POST" && child) || (method == "PUT" && resource) {
				flows[i].FollowUps = append(flows[i].FollowUps, other.ID)
			}
		}
	}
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
