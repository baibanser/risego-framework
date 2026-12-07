// Package routegen 扫描控制器并生成路由注册代码（`rise route:gen` 的实现）。
//
// 它把「约定」变成「显式注册」：扫描 app/<模块>/controller/*.go，
// 找出符合 func(*rise.Context) (any, error) 的方法，产出一个普通的注册函数。
// 生成结果是可读、可 diff 的 Go 代码，运行期零反射。
package routegen

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Method 是控制器上的一个可路由方法。
type Method struct {
	Name string // Go 方法名
	Path string // URL 片段，如 read
}

// Controller 是一个控制器。
type Controller struct {
	Module    string // 模块名（app/<module>/controller）
	Type      string // 类型名，如 User
	Ctor      string // 构造函数名，如 NewUser
	PkgName   string // 包名，通常是 controller
	PkgPath   string // import 路径
	BasePath  string // 控制器根路径，如 /user、/admin/user、空串表示根
	Methods   []Method
	FileOrder int
}

// Result 是扫描结果。
type Result struct {
	Controllers []*Controller
	RouteCount  int
}

// Scan 扫描 root/app 下所有控制器。
func Scan(root, modulePath string) (*Result, error) {
	appDir := filepath.Join(root, "app")

	info, err := os.Stat(appDir)
	if err != nil || !info.IsDir() {
		return &Result{}, nil // 没有 app 目录不算错误
	}

	var ctrls []*Controller
	order := 0

	err = filepath.WalkDir(appDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		// 只认 controller 目录下的文件
		if filepath.Base(filepath.Dir(path)) != "controller" {
			return nil
		}

		// G1：pkgPath 与 module 的推导都依赖约定布局
		// app/<module>/controller/（文件恰好三层深）。偏离时推导必然失真
		// ——直接放在 app/controller/ 下会产出 demo/app/app/... 双 app
		// import 且 module 误判，嵌套 controller 子目录会丢掉 module 段，
		// 生成的代码编译不过且报错不指向根因。宁可在此报清晰错误。
		grandparent := filepath.ToSlash(filepath.Dir(filepath.Dir(filepath.Dir(path))))
		if grandparent != filepath.ToSlash(appDir) {
			return fmt.Errorf("routegen: %s 不在 app/<module>/controller/ 约定布局下"+
				"（控制器文件必须直接位于 controller 目录一层），无法生成路由", path)
		}

		module := moduleOf(root, path)
		found, err := parseFile(path, module, modulePath)
		if err != nil {
			return err
		}

		for _, c := range found {
			c.FileOrder = order
			order++
			ctrls = append(ctrls, c)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.SliceStable(ctrls, func(i, j int) bool {
		if ctrls[i].Module != ctrls[j].Module {
			return ctrls[i].Module < ctrls[j].Module
		}
		if ctrls[i].Type != ctrls[j].Type {
			return ctrls[i].Type < ctrls[j].Type
		}
		return ctrls[i].FileOrder < ctrls[j].FileOrder
	})

	res := &Result{Controllers: ctrls}
	for _, c := range ctrls {
		res.RouteCount += len(c.Methods)
	}
	return res, nil
}

// moduleOf 从 app/<module>/controller/... 里取出模块名。
func moduleOf(root, path string) string {
	rel, err := filepath.Rel(filepath.Join(root, "app"), path)
	if err != nil {
		return "index"
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) >= 2 {
		return parts[0]
	}
	return "index"
}

// parseFile 解析单个 Go 文件，提取控制器与可路由方法。
func parseFile(path, module, modulePath string) ([]*Controller, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("routegen: parse %s: %w", path, err)
	}

	pkgName := file.Name.Name
	rel, _ := filepath.Rel(filepath.Dir(filepath.Dir(filepath.Dir(path))), filepath.Dir(path))
	pkgPath := strings.TrimSuffix(modulePath+"/app/"+filepath.ToSlash(rel), "/")

	// 找到所有构造函数：func NewX() *X
	ctors := map[string]string{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Type.Results == nil {
			continue
		}
		if len(fn.Type.Results.List) != 1 || len(fn.Type.Params.List) != 0 {
			continue
		}
		if !strings.HasPrefix(fn.Name.Name, "New") {
			continue
		}
		star, ok := fn.Type.Results.List[0].Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		ident, ok := star.X.(*ast.Ident)
		if !ok {
			continue
		}
		ctors[ident.Name] = fn.Name.Name
	}

	var out []*Controller
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) != 1 {
			continue
		}

		star, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		recv, ok := star.X.(*ast.Ident)
		if !ok {
			continue
		}
		typeName := recv.Name

		if !isHandler(fn.Type) {
			continue
		}
		// 方法上标注 rise:ignore 表示"路由由手写接管"（例如需要路径参数）
		if hasIgnore(fn.Doc) {
			continue
		}

		c := findOrAdd(&out, typeName, module, pkgName, pkgPath, ctors)
		if c == nil {
			continue
		}
		c.Methods = append(c.Methods, Method{Name: fn.Name.Name, Path: PathOf(fn.Name.Name)})
	}

	// 计算根路径
	for _, c := range out {
		c.BasePath = BasePathOf(module, c.Type)
	}
	return out, nil
}

func findOrAdd(list *[]*Controller, typeName, module, pkgName, pkgPath string, ctors map[string]string) *Controller {
	ctor, ok := ctors[typeName]
	if !ok {
		return nil // 没有构造函数，无法实例化
	}

	for _, c := range *list {
		if c.Type == typeName {
			return c
		}
	}

	c := &Controller{
		Module:  module,
		Type:    typeName,
		Ctor:    ctor,
		PkgName: pkgName,
		PkgPath: pkgPath,
	}
	*list = append(*list, c)
	return c
}

// isHandler 判断方法签名是否为 func(*rise.Context) (any, error)。
func isHandler(ft *ast.FuncType) bool {
	if ft.Params == nil || ft.Results == nil {
		return false
	}

	// 恰好一个参数，类型是 *xxx.Context
	paramCount := 0
	for _, p := range ft.Params.List {
		n := len(p.Names)
		if n == 0 {
			n = 1
		}
		paramCount += n
	}
	if paramCount != 1 {
		return false
	}

	star, ok := ft.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Context" {
		return false
	}

	// 恰好两个返回值：any、error
	if len(ft.Results.List) != 2 {
		return false
	}
	if !isIdent(ft.Results.List[1].Type, "error") {
		return false
	}
	return true
}

// hasIgnore 判断方法文档里是否带 rise:ignore 标注。
//
//	// Hello 打招呼。
//	// rise:ignore  —— 路由在 route/web.go 手写，因为需要 :name 路径参数
//	func (c *Index) Hello(ctx *rise.Context) (any, error)
func hasIgnore(doc *ast.CommentGroup) bool {
	if doc == nil {
		return false
	}
	for _, c := range doc.List {
		if strings.Contains(c.Text, "rise:ignore") {
			return true
		}
	}
	return false
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

// BasePathOf 计算控制器的根路径。
//
//	module=index, type=Index → ""        （根）
//	module=index, type=User  → "/user"
//	module=admin, type=Index → "/admin"
//	module=admin, type=User  → "/admin/user"
func BasePathOf(module, typeName string) string {
	name := Snake(typeName)

	isDefaultModule := module == "index" || module == ""
	isDefaultController := name == "index"

	var parts []string
	if !isDefaultModule {
		parts = append(parts, module)
	}
	if !isDefaultController {
		parts = append(parts, name)
	}
	if len(parts) == 0 {
		return ""
	}
	return "/" + strings.Join(parts, "/")
}

// PathOf 把方法名转成 URL 片段。
func PathOf(method string) string { return Snake(method) }

// Snake 把 Go 命名转成短横线/下划线路径片段（与 ThinkPHP 的 url_convert 一致）。
func Snake(s string) string {
	var b strings.Builder
	runes := []rune(s)
	for i, r := range runes {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				prev := runes[i-1]
				nextLower := i+1 < len(runes) && runes[i+1] >= 'a' && runes[i+1] <= 'z'
				if (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9') || (prev >= 'A' && prev <= 'Z' && nextLower) {
					b.WriteByte('_')
				}
			}
			b.WriteRune(r + ('a' - 'A'))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
