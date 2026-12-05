package arch_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const modulePrefix = "github.com/monicafaye/TypX/"

func repoRoot(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	return abs
}

func packageImports(t *testing.T, root, relPkg string) []string {
	t.Helper()
	dir := filepath.Join(root, filepath.FromSlash(relPkg))
	entries, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatalf("glob %s: %v", relPkg, err)
	}
	fset := token.NewFileSet()
	seen := make(map[string]struct{})
	for _, path := range entries {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, imp := range f.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			seen[p] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func isStdlib(imp string) bool {
	return !strings.Contains(imp, ".")
}

// TestPackageImportBoundaries enforces TypX's decoupled module dependency graph.
// Cross-module coordination belongs in internal/typst/features seams.
func TestPackageImportBoundaries(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)

	// 1. stdlib-only packages.
	for _, pkg := range []string{"internal/typst", "internal/views"} {
		for _, imp := range packageImports(t, root, pkg) {
			if !isStdlib(imp) {
				t.Errorf("%s must stay stdlib-only; forbidden import %q", pkg, imp)
			}
		}
	}

	// 2. internal/typst/conceal: never imports action, display, buffer, config, screen, lsp, or sibling typst packages.
	concealAllowedInternal := map[string]bool{
		modulePrefix + "internal/typst": true,
		modulePrefix + "internal/util":  true,
	}
	for _, imp := range packageImports(t, root, "internal/typst/conceal") {
		if strings.HasPrefix(imp, modulePrefix) && !concealAllowedInternal[imp] {
			t.Errorf("internal/typst/conceal may only import internal/typst and internal/util; forbidden import %q", imp)
		}
	}

	// 3. internal/typst/bib: stdlib + internal/{action,buffer,util} only (zero external YAML deps).
	bibAllowedInternal := map[string]bool{
		modulePrefix + "internal/action": true,
		modulePrefix + "internal/buffer": true,
		modulePrefix + "internal/util":   true,
	}
	for _, imp := range packageImports(t, root, "internal/typst/bib") {
		if isStdlib(imp) {
			continue
		}
		if !bibAllowedInternal[imp] {
			t.Errorf("internal/typst/bib must use only stdlib and internal/{action,buffer,util}; forbidden import %q", imp)
		}
	}

	// 4. Decoupled Typst/LSP modules must never import one another directly.
	decoupled := []string{
		"internal/lsp",
		"internal/typst/preview",
		"internal/typst/outline",
		"internal/typst/templates",
		"internal/typst/shortcuts",
		"internal/typst/bib",
	}
	decoupledSet := make(map[string]string, len(decoupled))
	for _, pkg := range decoupled {
		decoupledSet[modulePrefix+pkg] = pkg
	}
	for _, pkg := range decoupled {
		for _, imp := range packageImports(t, root, pkg) {
			if other, forbidden := decoupledSet[imp]; forbidden && other != pkg {
				t.Errorf("%s must not import %s directly; wire via internal/typst/features seams", pkg, other)
			}
		}
	}

	// 5. Inherited micro core packages never import internal/lsp or internal/typst/*,
	// with the single exception of internal/display importing internal/typst/conceal.
	microCore := []string{
		"internal/action",
		"internal/buffer",
		"internal/config",
		"internal/display",
		"internal/screen",
		"internal/views",
	}
	for _, pkg := range microCore {
		for _, imp := range packageImports(t, root, pkg) {
			if imp == modulePrefix+"internal/lsp" || strings.HasPrefix(imp, modulePrefix+"internal/typst") {
				if pkg == "internal/display" && imp == modulePrefix+"internal/typst/conceal" {
					continue
				}
				t.Errorf("micro core package %s must not import %q; use a narrow seam instead", pkg, imp)
			}
		}
	}
}

func exprName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		left := exprName(x.X)
		if left == "" {
			return x.Sel.Name
		}
		return left + "." + x.Sel.Name
	default:
		return ""
	}
}

func callPositionsInFunc(t *testing.T, f *ast.File, funcName string) map[string]token.Pos {
	t.Helper()
	positions := make(map[string]token.Pos)
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != funcName || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			name := exprName(call.Fun)
			if name != "" {
				if _, exists := positions[name]; !exists {
					positions[name] = call.Pos()
				}
			}
			return true
		})
		return positions
	}
	t.Fatalf("function %s not found", funcName)
	return nil
}

func assertCallOrder(t *testing.T, fnName string, positions map[string]token.Pos, ordered ...string) {
	t.Helper()
	for i, name := range ordered {
		pos, ok := positions[name]
		if !ok {
			t.Errorf("%s: expected call to %s", fnName, name)
			return
		}
		if i > 0 {
			prev := ordered[i-1]
			if positions[prev] >= pos {
				t.Errorf("%s: %s must be called before %s", fnName, prev, name)
			}
		}
	}
}

// TestStartupEventLoopAndTeardownOrder verifies load-bearing runtime call sequences in cmd/typx/typx.go.
func TestStartupEventLoopAndTeardownOrder(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filepath.Join(root, "cmd", "typx", "typx.go"), nil, 0)
	if err != nil {
		t.Fatalf("parse cmd/typx/typx.go: %v", err)
	}

	mainCalls := callPositionsInFunc(t, f, "main")
	assertCallOrder(t, "main", mainCalls, "preview.ProbeTerminal", "screen.Init")
	assertCallOrder(t, "main", mainCalls, "features.Init", "lsp.Init")

	doEventCalls := callPositionsInFunc(t, f, "DoEvent")
	assertCallOrder(t, "DoEvent", doEventCalls, "buffer.FlushObservers", "screen.Screen.Show", "screen.RunPostShowHooks")

	exitCalls := callPositionsInFunc(t, f, "exit")
	assertCallOrder(t, "exit", exitCalls, "preview.Shutdown", "lsp.Shutdown")
}

// TestSubprocessStdioIsolation ensures internal/lsp and internal/typst never wire
// spawned subprocesses directly to os.Stdout or os.Stderr (which corrupts the tcell screen).
func TestSubprocessStdioIsolation(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	fset := token.NewFileSet()
	for _, sub := range []string{"internal/lsp", "internal/typst"} {
		err := filepath.WalkDir(filepath.Join(root, filepath.FromSlash(sub)), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, parseErr := parser.ParseFile(fset, path, nil, 0)
			if parseErr != nil {
				t.Fatalf("parse %s: %v", path, parseErr)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				assign, ok := n.(*ast.AssignStmt)
				if !ok {
					return true
				}
				for i, lhs := range assign.Lhs {
					if i >= len(assign.Rhs) {
						continue
					}
					sel, ok := lhs.(*ast.SelectorExpr)
					if !ok || (sel.Sel.Name != "Stdout" && sel.Sel.Name != "Stderr") {
						continue
					}
					rhsName := exprName(assign.Rhs[i])
					if rhsName == "os.Stdout" || rhsName == "os.Stderr" {
						pos := fset.Position(assign.Pos())
						t.Errorf("%s:%d: subprocess %s assigned to %s; capture output instead of leaking onto tcell screen", pos.Filename, pos.Line, sel.Sel.Name, rhsName)
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", sub, err)
		}
	}
}

// TestCancelNotCalledBeforeCtxErr catches calling cancel() before reading ctx.Err(),
// which turns real errors into false context.Canceled results.
func TestCancelNotCalledBeforeCtxErr(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	fset := token.NewFileSet()
	for _, sub := range []string{"internal/lsp", "internal/typst"} {
		err := filepath.WalkDir(filepath.Join(root, filepath.FromSlash(sub)), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, parseErr := parser.ParseFile(fset, path, nil, 0)
			if parseErr != nil {
				t.Fatalf("parse %s: %v", path, parseErr)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				block, ok := n.(*ast.BlockStmt)
				if !ok {
					return true
				}
				seenCancel := false
				for _, stmt := range block.List {
					if es, ok := stmt.(*ast.ExprStmt); ok {
						if call, ok := es.X.(*ast.CallExpr); ok {
							name := exprName(call.Fun)
							if name == "cancel" || strings.HasSuffix(name, "Cancel") {
								seenCancel = true
								continue
							}
						}
					}
					if seenCancel {
						ast.Inspect(stmt, func(inner ast.Node) bool {
							call, ok := inner.(*ast.CallExpr)
							if !ok {
								return true
							}
							if strings.HasSuffix(exprName(call.Fun), ".Err") {
								pos := fset.Position(call.Pos())
								t.Errorf("%s:%d: ctx.Err() called after cancel() in same block; capture ctx.Err() before calling cancel()", pos.Filename, pos.Line)
							}
							return true
						})
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", sub, err)
		}
	}
}

var mdLinkRe = regexp.MustCompile(`\]\(([^)#]+)\)`)

// TestNoBrokenLocalDocLinks verifies local file links in AGENTS.md and README.md resolve on disk.
func TestNoBrokenLocalDocLinks(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	for _, doc := range []string{"AGENTS.md", "README.md"} {
		data, err := os.ReadFile(filepath.Join(root, doc))
		if err != nil {
			t.Fatalf("read %s: %v", doc, err)
		}
		for _, m := range mdLinkRe.FindAllStringSubmatch(string(data), -1) {
			target := strings.TrimSpace(m[1])
			if target == "" || strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
				continue
			}
			full := filepath.Join(root, filepath.FromSlash(target))
			if _, err := os.Stat(full); err != nil {
				t.Errorf("%s: broken local link %q (%v)", doc, target, err)
			}
		}
	}
}
