package hub

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"sort"
	"strconv"
	"strings"
)

const (
	temporalClientImport = "go.temporal.io/sdk/client"
	temporalWorkerImport = "go.temporal.io/sdk/worker"
	temporalServer       = "temporal-service"
)

// systemScan finds source-level framework roles. A discovered integration
// is a code observation, not an assertion about a live deployment.
type systemScan struct {
	parsed    map[string]bool
	factories map[string]string
	commandIndex
	goRoles
	statuses      []statusPair
	constants     map[string]string
	tests         map[string][]testReferences
	errorCodes    map[string][]codeSite
	errorReturns  map[string][]codeSite
	nodes         map[string]architectureNode
	edges         map[[3]string]architectureEdge
	constructors  map[string]string
	functions     map[string]string
	flowFacts     map[string][]flowFunction
	encoreWorkers map[string]string
}

func newSystemScan() *systemScan {
	return &systemScan{
		commandIndex: newCommandIndex(),
		goRoles:      goRoles{packages: make(map[string]string), fields: make(map[string]goType)},
		constants:    make(map[string]string),
		parsed:       make(map[string]bool),
		factories:    make(map[string]string),
		tests:        make(map[string][]testReferences), errorCodes: make(map[string][]codeSite),
		errorReturns: make(map[string][]codeSite),
		nodes:        make(map[string]architectureNode), edges: make(map[[3]string]architectureEdge),
		constructors: make(map[string]string), functions: make(map[string]string),
		flowFacts: make(map[string][]flowFunction), encoreWorkers: make(map[string]string),
	}
}

func (s *systemScan) node(id, name, kind, group, filename string) {
	node, ok := s.nodes[id]
	if !ok {
		node = architectureNode{ID: id, Name: name, Kind: kind, Group: group}
	}
	if filename != "" {
		node.Paths = addEvidence(node.Paths, filename)
	}
	s.nodes[id] = node
}

func (s *systemScan) edge(from, to, label, evidence string) {
	key := [3]string{from, to, label}
	edge := s.edges[key]
	edge.From, edge.To, edge.Label = from, to, label
	edge.Evidence = addEvidence(edge.Evidence, evidence)
	s.edges[key] = edge
}

func addEvidence(items []string, value string) []string {
	for _, item := range items {
		if item == value {
			return items
		}
	}
	return append(items, value)
}

func (s *systemScan) scan(filename string, body []byte) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, body, parser.ParseComments)
	if err != nil {
		return
	}

	s.parsed[filename] = true
	dir := path.Dir(filename)
	group := dir
	apiID, clientID, workerID := dir+":encore-api", dir+":temporal-client", dir+":temporal-worker"
	evidence := func(pos token.Pos) string {
		return filename + ":" + strconv.Itoa(fset.PositionFor(pos, false).Line)
	}
	aliases := make(map[string]string)
	for _, spec := range file.Imports {
		imp, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		alias := path.Base(imp)
		if spec.Name != nil {
			alias = spec.Name.Name
		}
		aliases[alias] = imp
	}

	s.scanEntries(dir, file, aliases, fset, evidence)
	s.goFile(dir, file, aliases)
	clientFields := temporalClientFields(file, aliases)
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		if fn.Recv == nil {
			s.functions[dir+":workflow:"+fn.Name.Name] = evidence(fn.Pos())
		}
		receiver, receiverType := methodReceiver(fn)
		params := map[string]goType{}
		for _, param := range fn.Type.Params.List {
			if typ := s.localType(param.Type, aliases); typ.dir != "" {
				for _, id := range param.Names {
					params[id.Name] = typ
				}
			}
		}
		facts := newFlowFunction(fn, evidence)
		facts.receiverType = receiverType
		s.observeBehavior(dir, fn, &facts, receiver, fset, evidence)
		if hasDirective(fn.Doc, "//encore:api") {
			s.node(apiID, file.Name.Name+" HTTP API", "encore-api", group, filename)
			api := s.nodes[apiID]
			api.Evidence = addEvidence(api.Evidence, evidence(fn.Pos()))
			s.nodes[apiID] = api
		}

		// RegisterWorkflow is associated with a worker created from the
		// Temporal Go SDK in the same function. This avoids treating an
		// unrelated method with the same name as a framework registration.
		workers := make(map[string]bool)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.AssignStmt:
				for i, rhs := range n.Rhs {
					if i >= len(n.Lhs) {
						break
					}
					id, ok := n.Lhs[i].(*ast.Ident)
					if !ok {
						continue
					}
					if sdkCall(rhs, aliases, temporalWorkerImport, "New") {
						workers[id.Name] = true
						s.node(workerID, file.Name.Name+" Temporal Worker", "temporal-worker", group, filename)
						s.node(temporalServer, "Temporal service", "external-service", "", "")
						s.edge(workerID, temporalServer, "configures a task queue worker", evidence(rhs.Pos()))
						if fn.Name.Name == "initService" {
							s.encoreWorkers[dir] = evidence(rhs.Pos())
						}
					}
					if sdkCall(rhs, aliases, temporalClientImport, "Dial", "DialContext", "NewLazyClient") {
						s.node(clientID, file.Name.Name+" Temporal Client", "temporal-client", group, filename)
						s.node(temporalServer, "Temporal service", "external-service", "", "")
						s.edge(clientID, temporalServer, "connects to Temporal", evidence(rhs.Pos()))
						if fn.Name.Name == "initService" {
							s.constructors[dir] = evidence(rhs.Pos())
						}
					}
				}

			case *ast.CompositeLit:
				facts.observeCommand(n, evidence)
			case *ast.CallExpr:
				s.goCallSite(dir, n, aliases, params, evidence)
				facts.observeCall(n, aliases, evidence)
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok {
					break
				}
				if signal, ok := workflowServiceSignal(n, receiver, clientFields[receiverType]); ok {
					s.node(clientID, file.Name.Name+" Temporal Client", "temporal-client", group, filename)
					s.node(temporalServer, "Temporal service", "external-service", "", "")
					label := "signals workflow via RPC"
					if signal.requestID {
						label += " with request ID"
					}
					s.edge(clientID, temporalServer, label, evidence(n.Pos()))
					facts.addSignal(signal.name, evidence(n.Pos()), nonemptySignalField(fn.Body, n, signal.requestField))
				}
				if field, ok := sel.X.(*ast.SelectorExpr); ok {
					if owner, ok := field.X.(*ast.Ident); ok && owner.Name == receiver && clientFields[receiverType][field.Sel.Name] {
						if label := temporalClientOperation(sel.Sel.Name); label != "" {
							s.node(clientID, file.Name.Name+" Temporal Client", "temporal-client", group, filename)
							s.node(temporalServer, "Temporal service", "external-service", "", "")
							s.edge(clientID, temporalServer, label, evidence(n.Pos()))
							switch sel.Sel.Name {
							case "ExecuteWorkflow", "QueryWorkflow", "QueryWorkflowWithOptions", "GetWorkflow":
								facts.operations = append(facts.operations, messageStep("Client", "Temporal", label, evidence(n.Pos())))
							}
							if sel.Sel.Name == "SignalWorkflow" && len(n.Args) >= 4 {
								facts.addSignal(signalName(n.Args[3]), evidence(n.Pos()), "")
							}
						}
					}
				}
				local, ok := sel.X.(*ast.Ident)
				if !ok || !workers[local.Name] {
					break
				}
				switch sel.Sel.Name {
				case "Start", "Run":
					s.edge(workerID, temporalServer, "polls task queue", evidence(n.Pos()))
				case "RegisterWorkflow", "RegisterWorkflowWithOptions":
					if len(n.Args) > 0 {
						if workflow, ok := n.Args[0].(*ast.Ident); ok {
							id := dir + ":workflow:" + workflow.Name
							s.node(id, workflow.Name, "temporal-workflow", group, filename)
							s.edge(workerID, id, "registers workflow", evidence(n.Pos()))
						}
					}
				}
			case *ast.IfStmt:
				facts.observeClose(n, evidence)
			}
			return true
		})
		s.flowFacts[dir] = append(s.flowFacts[dir], facts)
	}
}

func hasDirective(doc *ast.CommentGroup, directive string) bool {
	if doc != nil {
		for _, comment := range doc.List {
			if comment.Text == directive || strings.HasPrefix(comment.Text, directive+" ") || strings.HasPrefix(comment.Text, directive+"\t") {
				return true
			}
		}
	}
	return false
}

func sdkCall(expr ast.Expr, aliases map[string]string, importPath string, methods ...string) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || aliases[pkg.Name] != importPath {
		return false
	}
	for _, method := range methods {
		if sel.Sel.Name == method {
			return true
		}
	}
	return false
}

func (s *systemScan) graph() architectureGraph {
	for dir, source := range s.constructors {
		if _, ok := s.nodes[dir+":encore-api"]; ok {
			s.edge(dir+":encore-api", dir+":temporal-client", "initializes service client", source)
		}
	}
	for dir, source := range s.encoreWorkers {
		if _, ok := s.nodes[dir+":encore-api"]; ok {
			s.edge(dir+":encore-api", dir+":temporal-worker", "creates worker in service process", source)
		}
	}
	graph := architectureGraph{}
	for _, node := range s.nodes {
		if source := s.functions[node.ID]; node.Kind == "temporal-workflow" && source != "" {
			node.Evidence = addEvidence(node.Evidence, source)
			filename := source[:strings.LastIndexByte(source, ':')]
			node.Paths = addEvidence(node.Paths, filename)
		}
		graph.Nodes = append(graph.Nodes, node)
	}
	for _, edge := range s.edges {
		graph.Edges = append(graph.Edges, edge)
	}
	sort.Slice(graph.Nodes, func(i, j int) bool { return graph.Nodes[i].ID < graph.Nodes[j].ID })
	sort.Slice(graph.Edges, func(i, j int) bool {
		a, b := graph.Edges[i], graph.Edges[j]
		if a.From != b.From {
			return a.From < b.From
		}
		if a.To != b.To {
			return a.To < b.To
		}
		return a.Label < b.Label
	})
	return graph
}

func methodReceiver(fn *ast.FuncDecl) (string, string) {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return "", ""
	}
	field := fn.Recv.List[0]
	if len(field.Names) == 0 {
		return "", ""
	}
	typ := field.Type
	if pointer, ok := typ.(*ast.StarExpr); ok {
		typ = pointer.X
	}
	if id, ok := typ.(*ast.Ident); ok {
		return field.Names[0].Name, id.Name
	}
	return "", ""
}

func temporalClientFields(file *ast.File, aliases map[string]string) map[string]map[string]bool {
	fields := make(map[string]map[string]bool)
	for _, decl := range file.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok || group.Tok != token.TYPE {
			continue
		}
		for _, spec := range group.Specs {
			spec := spec.(*ast.TypeSpec)
			structure, ok := spec.Type.(*ast.StructType)
			if !ok {
				continue
			}
			for _, field := range structure.Fields.List {
				sel, ok := field.Type.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Client" {
					continue
				}
				id, ok := sel.X.(*ast.Ident)
				if !ok || aliases[id.Name] != temporalClientImport {
					continue
				}
				if fields[spec.Name.Name] == nil {
					fields[spec.Name.Name] = make(map[string]bool)
				}
				for _, name := range field.Names {
					fields[spec.Name.Name][name.Name] = true
				}
			}
		}
	}
	return fields
}

func temporalClientOperation(method string) string {
	switch method {
	case "ExecuteWorkflow":
		return "starts workflow"
	case "SignalWorkflow", "SignalWithStartWorkflow":
		return "signals workflow"
	case "QueryWorkflow", "QueryWorkflowWithOptions":
		return "queries workflow"
	case "GetWorkflow":
		return "reads workflow result"
	default:
		return ""
	}
}
