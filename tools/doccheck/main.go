// Command doccheck 检查公开包里是否有导出符号缺少文档注释。
//
//	go run ./tools/doccheck        # 有缺失时退出码 1
//
// 只看「有没有」，不看「写得好不好」——后者没法自动判定。
// pkg.go.dev 上缺注释的符号会显得很不专业，而这是用户 go get 之后
// 第一眼看到的东西，所以把它做成 CI 门禁。
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	bad := 0
	fset := token.NewFileSet()

	filepath.Walk(root, func(path string, fi os.FileInfo, err error) error {
		if err != nil || !fi.IsDir() {
			return nil
		}
		base := filepath.Base(path)
		if path != root {
			switch base {
			case "internal", "spikes", "examples", "testdata":
				return filepath.SkipDir
			}
			if strings.HasPrefix(base, ".") {
				return filepath.SkipDir
			}
		}

		// 不用 parser.ParseDir：它已被标记废弃（不处理 build tags）。
		// 逐文件 ParseFile 再按包名归组，对检查注释这件事足够。
		entries, rerr := os.ReadDir(path)
		if rerr != nil {
			return nil
		}

		pkgs := map[string][]*ast.File{}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			f, ferr := parser.ParseFile(fset, filepath.Join(path, name), nil, parser.ParseComments)
			if ferr != nil {
				continue
			}
			pkgs[f.Name.Name] = append(pkgs[f.Name.Name], f)
		}

		for pkgName, pkgFiles := range pkgs {
			_ = pkgName
			var missing []string
			hasPkgDoc := false

			for _, f := range pkgFiles {
				if f.Doc != nil {
					hasPkgDoc = true
				}

				for _, d := range f.Decls {
					switch decl := d.(type) {
					case *ast.FuncDecl:
						if !decl.Name.IsExported() {
							continue
						}
						if decl.Doc == nil {
							recv := ""
							if decl.Recv != nil && len(decl.Recv.List) > 0 {
								rt := typeName(decl.Recv.List[0].Type)
								// 未导出类型的方法不出现在 pkg.go.dev 的类型列表里
								if rt == "" || (rt[0] >= 'a' && rt[0] <= 'z') {
									continue
								}
								recv = "(*" + rt + ")."
							}
							missing = append(missing, "func "+recv+decl.Name.Name)
						}

					case *ast.GenDecl:
						for _, spec := range decl.Specs {
							switch s := spec.(type) {
							case *ast.TypeSpec:
								if !s.Name.IsExported() {
									continue
								}
								if specDoc(decl, s.Doc) == nil {
									missing = append(missing, "type "+s.Name.Name)
								}
							case *ast.ValueSpec:
								// 行尾注释也算（`KindBasic = "basic" // ...` 是枚举的常见写法）
								if specDoc(decl, s.Doc) != nil || s.Comment != nil {
									continue
								}
								for _, nm := range s.Names {
									if nm.IsExported() {
										missing = append(missing, "value "+nm.Name)
									}
								}
							}
						}
					}
				}
			}

			if len(missing) == 0 && hasPkgDoc {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			fmt.Printf("\n%s\n", rel)
			if !hasPkgDoc {
				fmt.Println("  [缺少包注释]")
				bad++
			}
			for _, m := range missing {
				fmt.Println("  " + m)
				bad++
			}
		}
		return nil
	})

	if bad > 0 {
		fmt.Printf("\n共 %d 处缺少文档注释。\n", bad)
		os.Exit(1)
	}
}

// specDoc 取 spec 的注释：非分组声明（type Foo）的注释挂在 GenDecl 上，
// 分组声明（type ( A; B )）才挂在各自 spec 上。
func specDoc(decl *ast.GenDecl, specDoc *ast.CommentGroup) *ast.CommentGroup {
	if specDoc != nil {
		return specDoc
	}
	if !decl.Lparen.IsValid() {
		return decl.Doc
	}
	return nil
}

func typeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return typeName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return typeName(t.X)
	case *ast.IndexListExpr:
		return typeName(t.X)
	}
	return "?"
}
