package hub

import (
	"go/ast"
	"go/token"
	"path"
	"slices"
	"strings"
)

// Resolve literal Cobra registrations in the selected tree. Keep package and
// function scope separate: dozens of command builders use a local named cmd.
type commandIndex struct {
	commands                   []commandEntry
	uses, parents, packageDirs map[string]string
	builders, bindings, flags  map[string]string
}

func newCommandIndex() commandIndex {
	return commandIndex{
		uses: make(map[string]string), parents: make(map[string]string), packageDirs: make(map[string]string),
		builders: make(map[string]string), bindings: make(map[string]string), flags: make(map[string]string),
	}
}

type commandEntry struct {
	dir, key, name, summary, source string
	calls                           []commandCall
}

type commandCall struct {
	method, factory, pkg, source, when string
}

func commandBinding(dir string, parents []ast.Node, name string) string {
	for i := len(parents) - 1; i >= 0; i-- {
		if fn, ok := parents[i].(*ast.FuncDecl); ok && fn.Name.Name != "init" {
			return dir + ":" + fn.Name.Name + ":" + name
		}
	}
	return dir + ":" + name
}

// Connect a builder's returned command to its registered variable, including
// same-package builders defined in files visited later in Git tree order.
func (c *commandIndex) observeBuilder(dir string, fn *ast.FuncDecl, imports map[string]string) {
	if fn.Recv != nil || fn.Body == nil {
		return
	}
	for _, stmt := range fn.Body.List {
		switch st := stmt.(type) {
		case *ast.AssignStmt:
			if len(st.Lhs) != 1 || len(st.Rhs) != 1 {
				continue
			}
			id, ok := st.Lhs[0].(*ast.Ident)
			if !ok {
				continue
			}
			call, ok := st.Rhs[0].(*ast.CallExpr)
			if !ok {
				continue
			}
			if name, ok := call.Fun.(*ast.Ident); ok {
				c.bindings[commandBinding(dir, []ast.Node{fn}, id.Name)] = dir + ":" + name.Name
			}
		case *ast.ReturnStmt:
			if len(st.Results) != 1 || fn.Type.Results == nil || len(fn.Type.Results.List) != 1 {
				continue
			}
			ptr, ok := fn.Type.Results.List[0].Type.(*ast.StarExpr)
			if !ok {
				continue
			}
			sel, ok := ptr.X.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Command" {
				continue
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || imports[pkg.Name] != "github.com/spf13/cobra" {
				continue
			}
			if id, ok := st.Results[0].(*ast.Ident); ok {
				c.builders[dir+":"+fn.Name.Name] = commandBinding(dir, []ast.Node{fn}, id.Name)
			}
		}
	}
}

func (c *commandIndex) observeRegistration(dir string, call *ast.CallExpr, parents []ast.Node, ref func(token.Pos) string) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if ok && sel.Sel.Name == "BoolVar" && len(call.Args) >= 3 {
		flags, ok := sel.X.(*ast.CallExpr)
		arg, ptr := call.Args[0].(*ast.UnaryExpr)
		if ok && ptr && arg.Op == token.AND && isIdent(call.Args[2], "false") {
			fn, flag := flags.Fun.(*ast.SelectorExpr)
			value, id := arg.X.(*ast.Ident)
			if flag && id && fn.Sel.Name == "Flags" {
				if owner, ok := fn.X.(*ast.Ident); ok {
					if name := literalString(call.Args[1]); name != "" {
						c.flags[commandBinding(dir, parents, owner.Name)+":"+value.Name] = "--" + name
					}
				}
			}
		}
	}
	if !ok || sel.Sel.Name != "AddCommand" {
		return
	}
	owner, ok := sel.X.(*ast.Ident)
	if !ok {
		return
	}
	parent := commandBinding(dir, parents, owner.Name)
	for _, arg := range call.Args {
		var key string
		switch a := arg.(type) {
		case *ast.Ident:
			key = commandBinding(dir, parents, a.Name)
		case *ast.UnaryExpr:
			if lit, ok := a.X.(*ast.CompositeLit); ok {
				key = ref(lit.Pos())
			}
		}
		if key != "" {
			c.parents[key] = parent
		}
	}
}

func (c *commandIndex) observeCommand(dir string, x *ast.CompositeLit, parents []ast.Node, imports map[string]string, fset *token.FileSet, ref func(token.Pos) string) {
	typ, ok := x.Type.(*ast.SelectorExpr)
	if !ok || typ.Sel.Name != "Command" {
		return
	}
	pkg, ok := typ.X.(*ast.Ident)
	if !ok || imports[pkg.Name] != "github.com/spf13/cobra" {
		return
	}
	entry := commandEntry{dir: dir, source: ref(x.Pos()), key: ref(x.Pos())}
	for i := len(parents) - 2; i >= 0; i-- {
		switch n := parents[i].(type) {
		case *ast.UnaryExpr:
			continue
		case *ast.ValueSpec:
			if len(n.Names) == 1 {
				entry.key = commandBinding(dir, parents, n.Names[0].Name)
			}
		case *ast.AssignStmt:
			if len(n.Lhs) == 1 {
				if id, ok := n.Lhs[0].(*ast.Ident); ok {
					entry.key = commandBinding(dir, parents, id.Name)
				}
			}
		}
		break
	}
	var handler *ast.FuncLit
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
	if entry.name == "" {
		return
	}
	c.uses[entry.key] = entry.name
	if handler == nil {
		return
	}
	locals := map[string]string{}
	var stack []ast.Node
	ast.Inspect(handler.Body, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return false
		}
		if _, nested := n.(*ast.FuncLit); nested {
			return false
		}
		stack = append(stack, n)
		if a, ok := n.(*ast.AssignStmt); ok && len(a.Lhs) > 0 && len(a.Rhs) == 1 {
			if id, ok := a.Lhs[0].(*ast.Ident); ok {
				if call, ok := a.Rhs[0].(*ast.CallExpr); ok {
					if factory, ok := call.Fun.(*ast.Ident); ok {
						locals[id.Name] = dir + ":" + factory.Name
					}
				}
			}
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		// A package-level call is resolved by its exact module path. Methods
		// sharing a command prefix require a resolved constructor below.
		entry.calls = append(entry.calls, commandCall{method: sel.Sel.Name, factory: locals[id.Name], pkg: imports[id.Name], source: ref(call.Pos()), when: branchCondition(stack, fset, n.Pos())})
		return true
	})
	c.commands = append(c.commands, entry)
}

func (c *commandIndex) commandPath(cmd commandEntry) (string, string) {
	name := cmd.name
	seen := map[string]bool{cmd.key: true}
	for key := c.parents[cmd.key]; key != ""; key = c.parents[key] {
		if seen[key] || c.uses[key] == "" {
			return "", ""
		}
		seen[key] = true
		// A root attached to commands in init has a package-scoped binding.
		// Builders with inline subcommands have function-scoped bindings.
		if c.parents[key] == "" && strings.Count(key, ":") == 1 {
			return c.uses[key], name
		}
		name = c.uses[key] + " " + name
	}
	return "", name
}

func (s *systemScan) resolveCall(cmd commandEntry, call commandCall, methods map[string][]flowFunction) (flowFunction, string, bool) {
	var found []flowFunction
	name := strings.ReplaceAll(cmd.name, "-", "")
	exact := strings.EqualFold(name, call.method)
	if call.pkg != "" {
		dir, ok := s.packageDirs[call.pkg]
		if !ok || !exact {
			return flowFunction{}, "", false
		}
		for _, fn := range s.flowFacts[dir] {
			if fn.name == call.method && fn.receiverType == "" {
				found = append(found, fn)
			}
		}
		if len(found) == 1 {
			return found[0], path.Base(call.pkg), true
		}
		return flowFunction{}, "", false
	}
	required := s.factories[call.factory]
	if !exact {
		// A typed receiver and a whole name segment distinguish SealPrepare
		// from Sealed and RetrieveContext from RetrieveContextCache.
		variant := len(call.method) > len(name) && strings.EqualFold(call.method[:len(name)], name) && call.method[len(name)] >= 'A' && call.method[len(name)] <= 'Z'
		retrieve := strings.HasPrefix(call.method, "Retrieve") && strings.EqualFold(call.method[len("Retrieve"):], name)
		if required == "" || (!variant && !retrieve) {
			return flowFunction{}, "", false
		}
	}
	for _, fn := range methods[call.method] {
		if required == "" || fn.receiverType == required {
			found = append(found, fn)
		}
	}
	if len(found) != 1 {
		return flowFunction{}, "", false
	}
	return found[0], found[0].receiverType, true
}

func (s *systemScan) commandFlows() []architectureFlow {
	var flows []architectureFlow
	for key, factory := range s.bindings {
		if returned := s.builders[factory]; returned != "" && s.parents[key] != "" {
			s.parents[returned] = s.parents[key]
		}
	}
	methods := map[string][]flowFunction{}
	for _, funcs := range s.flowFacts {
		for _, f := range funcs {
			if f.receiverType != "" {
				methods[f.name] = append(methods[f.name], f)
			}
		}
	}
	counts := map[string]int{}
	for _, cmd := range s.commands {
		_, name := s.commandPath(cmd)
		counts[cmd.dir+":"+name]++
	}
	for _, cmd := range s.commands {
		executable, name := s.commandPath(cmd)
		if name == "" || counts[cmd.dir+":"+name] != 1 {
			continue
		}
		flow := architectureFlow{ID: cmd.dir + ":cli:" + name, Name: name, Executable: executable, Origin: "inferred", Route: "CLI " + name, Summary: cmd.summary,
			Steps: []architectureFlowStep{messageStep("Shell", "CLI", "CLI · "+name, cmd.source)}}
		var body []architectureFlowStep
		for _, call := range cmd.calls {
			target, owner, ok := s.resolveCall(cmd, call, methods)
			if !ok {
				continue
			}
			step := messageStep("CLI", owner, owner+"."+target.name, target.source)
			step.Evidence = addEvidence(step.Evidence, call.source)
			step.When = call.when
			step.Argument = s.flags[cmd.key+":"+call.when]
			flow.Steps = append(flow.Steps, step)
			body = target.methodCalls
			file, _ := architectureReference(target.source)
			for _, test := range s.relatedTests(path.Dir(file), flow, target.name) {
				if !slices.Contains(flow.Tests, test) {
					flow.Tests = append(flow.Tests, test)
				}
			}
		}
		if len(flow.Steps) < 2 {
			continue
		}
		if len(flow.Steps) > 2 || flow.Steps[1].When != "" {
			// These are call sites, not a claim that every branch runs in order.
			flow.Branches, flow.Partial = true, true
		} else {
			flow.Steps = append(flow.Steps, body...)
			flow.Partial = len(body) == 0
		}
		flows = append(flows, flow)
	}
	return flows
}
