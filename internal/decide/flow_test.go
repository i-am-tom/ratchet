package decide

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type flow struct {
	fset  *token.FileSet
	fn    string
	n     int
	lines []string
}

func (f *flow) src(n ast.Node) string {
	var b bytes.Buffer
	printer.Fprint(&b, f.fset, n)
	return strings.Join(strings.Fields(b.String()), " ")
}

func (f *flow) node(shape, label string) string {
	id := fmt.Sprintf("%s%d", f.fn, f.n)
	f.n++
	label = strings.NewReplacer("&", "#amp;", `"`, "#quot;", "<", "#lt;", ">", "#gt;").Replace(label)
	f.lines = append(f.lines, fmt.Sprintf("    %s%c\"%s\"%c", id, shape[0], label, shape[1]))
	return id
}

func (f *flow) edge(from, label, to string) {
	if label != "" {
		label = "|" + label + "|"
	}
	f.lines = append(f.lines, fmt.Sprintf("    %s -->%s %s", from, label, to))
}

func (f *flow) block(stmts []ast.Stmt, next string) string {
	for k := len(stmts) - 1; k >= 0; k-- {
		next = f.stmt(stmts[k], next)
	}
	return next
}

func (f *flow) init(s ast.Stmt, entry string) string {
	if s == nil {
		return entry
	}
	id := f.node("[]", f.src(s))
	f.edge(id, "", entry)
	return id
}

func (f *flow) stmt(s ast.Stmt, next string) string {
	switch s := s.(type) {
	case *ast.ReturnStmt:
		return f.node("()", f.src(s.Results[0]))
	case *ast.IfStmt:
		no := next
		if s.Else != nil {
			no = f.stmt(s.Else, next)
		}
		yes := f.block(s.Body.List, next)
		id := f.node("{}", f.src(s.Cond))
		f.edge(id, "yes", yes)
		f.edge(id, "no", no)
		return f.init(s.Init, id)
	case *ast.BlockStmt:
		return f.block(s.List, next)
	case *ast.SwitchStmt:
		entry := next
		for _, c := range s.Body.List {
			if c := c.(*ast.CaseClause); c.List == nil {
				entry = f.block(c.Body, next)
			}
		}
		for k := len(s.Body.List) - 1; k >= 0; k-- {
			c := s.Body.List[k].(*ast.CaseClause)
			if c.List == nil {
				continue
			}
			conds := make([]string, len(c.List))
			for j, e := range c.List {
				conds[j] = f.src(e)
			}
			yes := f.block(c.Body, next)
			id := f.node("{}", strings.Join(conds, " || "))
			f.edge(id, "yes", yes)
			f.edge(id, "no", entry)
			entry = id
		}
		return f.init(s.Init, entry)
	case *ast.RangeStmt:
		s.Body = &ast.BlockStmt{}
		id := f.node("[]", strings.TrimSuffix(f.src(s), " {}"))
		f.edge(id, "", next)
		return id
	}
	id := f.node("[]", f.src(s))
	f.edge(id, "", next)
	return id
}

func render(t *testing.T) string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "decide.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{"flowchart TD"}
	for _, d := range file.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		switch fd.Name.Name {
		case "issue", "discuss", "parent", "pr":
		default:
			continue
		}
		f := &flow{fset: fset, fn: fd.Name.Name}
		f.edge(f.fn+"_start", "", f.block(fd.Body.List, ""))
		out = append(out, "  subgraph "+f.fn, fmt.Sprintf("    %s_start([%s])", f.fn, f.fn))
		out = append(out, f.lines...)
		out = append(out, "  end")
	}
	return strings.Join(out, "\n") + "\n"
}

func TestFlow(t *testing.T) {
	got := render(t)
	path := filepath.Join("testdata", "flow.mmd")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("testdata/flow.mmd is stale; run go test ./internal/decide -update")
	}
}
