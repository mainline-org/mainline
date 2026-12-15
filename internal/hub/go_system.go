package hub

import (
	"go/ast"
	"go/token"
	"path"
	"slices"
	"sort"
	"strings"
)

// Only code with an observable role becomes a system component. Plain
// imports, utility packages and unbound interface calls belong in Code.
type goRoles struct {
	reads    []goCall
	packages map[string]string
	fields   map[string]goType
	calls    []goCall
}

type goType struct{ dir, name string }
type goCall struct{ from, to, owner, method, source string }

func (s *systemScan) localType(expr ast.Expr, imports map[string]string) goType {
	if ptr, ok := expr.(*ast.StarExpr); ok {
		expr = ptr.X
	}
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return goType{}
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok {
		return goType{}
	}
	return goType{s.packageDirs[imports[pkg.Name]], sel.Sel.Name}
}

func (s *systemScan) goFile(dir string, file *ast.File, imports map[string]string) {
	s.packages[dir] = file.Name.Name
	for _, decl := range file.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok || group.Tok != token.TYPE {
			continue
		}
		for _, spec := range group.Specs {
			def := spec.(*ast.TypeSpec)
			st, ok := def.Type.(*ast.StructType)
			if !ok {
				continue
			}
			for _, f := range st.Fields.List {
				if typ := s.localType(f.Type, imports); typ.dir != "" {
					for _, n := range f.Names {
						s.fields[dir+":"+def.Name.Name+"."+n.Name] = typ
					}
				}
			}
		}
	}
}

func (s *systemScan) goNode(dir, kind, role, ref string) string {
	id := dir + ":go"
	file, _ := architectureReference(ref)
	name := s.packages[dir]
	if role != "" && !strings.EqualFold(name, role) {
		name += " · " + role
	}
	s.node(id, name, kind, dir, file)
	node := s.nodes[id]
	if kind == "go-cli" || kind == "go-handler" && node.Kind != "go-cli" && node.Kind != "go-handler" {
		if kind == "go-handler" && !ast.IsExported(role) {
			name = s.packages[dir]
		}
		node.Kind, node.Name = kind, name
	}
	if len(node.Evidence) < 3 {
		node.Evidence = addEvidence(node.Evidence, ref)
	}
	s.nodes[id] = node
	return id
}

// Record calls through typed parameters and direct calls to a module
// package. Receiver field types can be declared in a later file.
func (s *systemScan) goCallSite(dir string, call *ast.CallExpr, imports map[string]string, params map[string]goType, ref func(token.Pos) string) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return
	}
	if typ := params[id.Name]; typ.dir != "" {
		s.calls = append(s.calls, goCall{dir, typ.dir, typ.name, sel.Sel.Name, ref(call.Pos())})
		return
	}
	pkg := imports[id.Name]
	if target := s.packageDirs[pkg]; target != "" {
		s.calls = append(s.calls, goCall{dir, target, "", sel.Sel.Name, ref(call.Pos())})
		return
	}
	switch pkg {
	case "os/exec":
		arg := 0
		if sel.Sel.Name == "CommandContext" {
			arg = 1
		} else if sel.Sel.Name != "Command" {
			return
		}
		if len(call.Args) > arg && literalString(call.Args[arg]) == "git" {
			s.goNode(dir, "git-adapter", "Git", ref(call.Pos()))
		}
	case "database/sql":
		if sel.Sel.Name == "Open" || sel.Sel.Name == "OpenDB" {
			s.goNode(dir, "persistence", "SQL", ref(call.Pos()))
		}
	case "net/http":
		switch sel.Sel.Name {
		case "Handle", "HandleFunc", "ListenAndServe", "ListenAndServeTLS":
			s.goNode(dir, "http-server", "HTTP server", ref(call.Pos()))
		case "NewRequest", "NewRequestWithContext":
			s.goNode(dir, "http-client", "HTTP client", ref(call.Pos()))
		}
	}
}

// For a design with file-specific boundaries, a second caller of the
// very same read can be shown as context. Keep this inference separate
// from authored design, related records and the execution sequence.
type designRead struct {
	edge         architectureEdge
	target, site string
}

func (s *systemScan) designReads(design architectureGraph) []designRead {
	if len(design.Nodes) == 0 {
		return nil
	}
	unique := func(file string) string {
		ids := componentsMatchingPaths(design, []string{file})
		if len(ids) == 1 {
			for id := range ids {
				return id
			}
		}
		return ""
	}
	var result []designRead
	for _, read := range s.reads {
		file, _ := architectureReference(read.source)
		from, to := unique(file), unique(read.to)
		if from != "" && to != "" && from != to {
			result = append(result, designRead{architectureEdge{From: from, To: to, Label: read.method, Evidence: []string{read.source}}, read.to + "." + read.owner + "." + read.method, read.source})
		}
	}
	return result
}

func (s *systemScan) goSystem(flows []architectureFlow) {
	for _, cmd := range s.commands {
		s.goNode(cmd.dir, "go-cli", "Cobra", cmd.source)
	}
	for i, f := range flows {
		if !strings.HasPrefix(f.Route, "CLI ") || len(f.Steps) == 0 {
			continue
		}
		dir, _, _ := strings.Cut(f.ID, ":cli:")
		from := dir + ":go"
		parts := []string{from}
		var owner, handlerDir string
		for _, step := range f.Steps {
			if len(step.Evidence) == 0 {
				continue
			}
			if step.From == "CLI" && len(step.Evidence) > 1 {
				file, _ := architectureReference(step.Evidence[0])
				owner, handlerDir = step.To, path.Dir(file)
				to := s.goNode(handlerDir, "go-handler", owner, step.Evidence[0])
				if from != to {
					s.edge(from, to, "calls handler", step.Evidence[1])
				}
				parts = addEvidence(parts, to)
			} else if step.From == owner && step.To != owner {
				if typ := s.fields[handlerDir+":"+owner+"."+step.To]; typ.dir != "" {
					parts = addEvidence(parts, typ.dir+":go")
				}
			}
		}
		flows[i].Components = parts
	}
	// Do not follow constructors by name alone. Require a concrete return
	// type with methods in that same module directory.
	types := map[goType]bool{}
	methods := map[goCall]string{}
	for dir, funcs := range s.flowFacts {
		for _, fn := range funcs {
			if fn.receiverType != "" && ast.IsExported(fn.name) && fn.name != "Error" && fn.name != "String" {
				types[goType{dir, fn.receiverType}] = true
			}
			key := goCall{to: dir, owner: fn.receiverType, method: fn.name}
			if _, exists := methods[key]; exists {
				methods[key] = ""
			} else {
				methods[key] = fn.source
			}
			for _, step := range fn.methodCalls {
				if step.To == step.From || len(step.Evidence) == 0 {
					continue
				}
				typ := s.fields[dir+":"+fn.receiverType+"."+step.To]
				if typ.dir != "" {
					s.calls = append(s.calls, goCall{dir, typ.dir, typ.name, step.Label, step.Evidence[0]})
				}
			}
		}
	}
	// Walk outward from concrete roles, independent of file discovery order.
	outgoing := map[string][]goCall{}
	sort.SliceStable(s.calls, func(i, j int) bool {
		a, b := s.calls[i], s.calls[j]
		if (a.owner == "") != (b.owner == "") {
			return a.owner != ""
		}
		return a.source < b.source
	})
	for _, c := range s.calls {
		outgoing[c.from] = append(outgoing[c.from], c)
	}
	var queue []string
	for dir := range outgoing {
		if _, ok := s.nodes[dir+":go"]; ok {
			queue = append(queue, dir)
		}
	}
	slices.Sort(queue)
	for i := 0; i < len(queue); i++ {
		for _, c := range outgoing[queue[i]] {
			from := s.nodes[c.from+":go"]
			if c.from == c.to {
				continue
			}
			source := methods[goCall{to: c.to, owner: c.owner, method: c.method}]
			if source == "" {
				continue
			}
			if c.owner != "" && strings.HasPrefix(c.method, "Read") {
				s.reads = append(s.reads, c)
			}
			label, role := "calls methods", c.owner
			if role == "" {
				if !strings.HasPrefix(c.method, "New") && !strings.HasPrefix(c.method, "Default") {
					continue
				}
				role = s.factories[c.to+":"+c.method]
				if !types[goType{c.to, role}] {
					continue
				}
				label = "constructs"
			}
			if _, exists := s.nodes[c.to+":go"]; !exists {
				queue = append(queue, c.to)
			}
			to := s.goNode(c.to, "go-service", role, source)
			s.goNode(c.from, "", "", c.source)
			// Prefer calls over construction alone for the same pair.
			if _, handler := s.edges[[3]string{from.ID, to, "calls handler"}]; handler {
				continue
			}
			if _, calls := s.edges[[3]string{from.ID, to, "calls methods"}]; calls && label == "constructs" {
				continue
			}
			s.edge(from.ID, to, label, c.source)
		}
	}
	for i := range flows {
		if !strings.HasPrefix(flows[i].Route, "CLI ") {
			continue
		}
		ids := flows[i].Components
		flows[i].Components = nil
		for _, id := range ids {
			if _, ok := s.nodes[id]; ok {
				flows[i].Components = append(flows[i].Components, id)
			}
		}
	}
}
