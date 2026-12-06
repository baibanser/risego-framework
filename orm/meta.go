package orm

import (
	"reflect"
	"strings"
	"sync"
	"time"
	"unicode"
)

// fieldMeta 是结构体字段到表字段的映射。
type fieldMeta struct {
	Column string // 表字段名
	Index  int    // 结构体字段序号
	Name   string // Go 字段名
	PK     bool
	Cast   string // 类型转换：json/array/timestamp/datetime/bool
}

// meta 是每个模型类型构建一次的元数据，运行期只查表、不再反射分析。
type meta struct {
	Table     string
	PK        string
	PKIndex   int
	Fields    []fieldMeta
	ColIndex  map[string]int // 列名 → Fields 下标
	BaseIndex int            // 嵌入 Base 的字段序号，-1 表示未嵌入

	// 自动时间戳
	CreatedAt    string
	CreatedIndex int
	UpdatedAt    string
	UpdatedIndex int

	// 软删除
	SoftBaseIndex int    // 嵌入 SoftDeletes 的字段序号，-1 表示不支持软删除
	SoftDelete    string // 软删除列名
	SoftIndex     int    // 软删除字段序号

	// 获取器 / 修改器：列名 → 方法序号（基于 *T 的方法集）
	Getters map[string]int
	Setters map[string]int

	// 关联：关联名（小写）→ 方法序号
	Relations map[string]int

	// 全局查询范围名（对应 TP 的 protected $globalScope）
	GlobalScopes []string
}

var preloaderType = reflect.TypeOf((*preloader)(nil)).Elem()

var metaCache sync.Map // reflect.Type → *meta

var (
	baseType    = reflect.TypeOf(Base{})
	softType    = reflect.TypeOf(SoftDeletes{})
	timeType    = reflect.TypeOf(time.Time{})
	timePtrType = reflect.TypeOf((*time.Time)(nil))
)

// metaOf 返回类型的元数据（带缓存）。
func metaOf(t reflect.Type) *meta {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if v, ok := metaCache.Load(t); ok {
		return v.(*meta)
	}
	m := buildMeta(t)
	metaCache.Store(t, m)
	return m
}

// TableNamer 允许模型覆盖推断出的表名（对应 ThinkPHP 的 protected $table）。
//
//	func (Post) TableName() string { return "posts" }
//
// 没有它，表名只能等于类型名的 snake_case——类型叫 Post 表就必须叫 post，
// 遇到既有库（表名是复数、带前缀）就无路可走。
type TableNamer interface {
	TableName() string
}

// GlobalScoper 允许模型声明全局查询范围（对应 ThinkPHP 的 protected $globalScope）。
//
//	func (u *User) GlobalScopes() []string { return []string{"active"} }
//
// 名字对应的范围方法与 ScopeXxx 相同（见 scope.go），所有查询自动应用；
// 单次查询想跳过时用 WithoutGlobalScopes()。
type GlobalScoper interface {
	GlobalScopes() []string
}

func buildMeta(t reflect.Type) *meta {
	m := &meta{
		Table:         snake(t.Name()),
		PK:            "id",
		PKIndex:       -1,
		ColIndex:      map[string]int{},
		BaseIndex:     -1,
		CreatedIndex:  -1,
		UpdatedIndex:  -1,
		SoftBaseIndex: -1,
		SoftIndex:     -1,
		Getters:       map[string]int{},
		Setters:       map[string]int{},
		Relations:     map[string]int{},
	}

	// 表名覆盖必须是「启动期一次」：meta 有缓存，运行期不再反射。
	if tn, ok := reflect.New(t).Interface().(TableNamer); ok {
		if name := tn.TableName(); name != "" {
			m.Table = name
		}
	}

	// 全局范围名同样启动期取一次。
	if gs, ok := reflect.New(t).Interface().(GlobalScoper); ok {
		m.GlobalScopes = gs.GlobalScopes()
	}

	for i := range t.NumField() {
		f := t.Field(i)

		// 内嵌类型的处理
		switch f.Type {
		case baseType:
			m.BaseIndex = i
			continue
		case softType:
			m.SoftBaseIndex = i
			m.SoftIndex = i
			m.SoftDelete = "deleted_at"
			continue
		}

		if f.PkgPath != "" { // 未导出字段
			continue
		}

		col := f.Tag.Get("db")
		if col == "-" {
			continue
		}
		if col == "" {
			col = snake(f.Name)
		}

		fm := fieldMeta{Column: col, Index: i, Name: f.Name, Cast: f.Tag.Get("cast")}

		if pk := f.Tag.Get("pk"); pk == "true" || pk == "1" {
			fm.PK = true
			m.PK = col
			m.PKIndex = i
		}

		// 约定：CreatedAt / UpdatedAt 自动成为时间戳字段
		if f.Type == timeType || f.Type == timePtrType {
			switch f.Name {
			case "CreatedAt":
				m.CreatedAt = col
				m.CreatedIndex = i
			case "UpdatedAt":
				m.UpdatedAt = col
				m.UpdatedIndex = i
			}
		}

		m.ColIndex[col] = len(m.Fields)
		m.Fields = append(m.Fields, fm)
	}

	scanAccessors(t, m)
	scanRelations(t, m)

	// 没有显式标注时，约定主键为 id
	if m.PKIndex < 0 {
		for _, f := range m.Fields {
			if f.Column == "id" {
				m.PK = f.Column
				m.PKIndex = f.Index
				break
			}
		}
	}
	return m
}

// scanAccessors 扫描 GetXxxAttr / SetXxxAttr 约定方法。
//
// 必须基于 *T 的方法集：模型方法通常是指针接收者，值类型看不到它们。
// 扫描只在元数据构建时做一次（每个类型），运行期只查 map。
func scanAccessors(t reflect.Type, m *meta) {
	pt := reflect.PointerTo(t)

	for i := range pt.NumMethod() {
		method := pt.Method(i)
		name := method.Name

		var kind string
		switch {
		case strings.HasPrefix(name, "Get") && strings.HasSuffix(name, "Attr"):
			kind = "get"
		case strings.HasPrefix(name, "Set") && strings.HasSuffix(name, "Attr"):
			kind = "set"
		default:
			continue
		}

		col := snake(name[3 : len(name)-4])
		if col == "" {
			continue
		}

		// 签名必须是 func(v any) any
		ft := method.Type
		if ft.NumIn() != 2 || ft.NumOut() != 1 {
			continue
		}

		if kind == "get" {
			m.Getters[col] = i
		} else {
			m.Setters[col] = i
		}
	}
}

// scanRelations 扫描返回关联描述符的方法。
//
// 判定方式：无入参、单个返回值、且返回值实现了 preloader。
// 这样用户不必额外注册，声明一个 Posts() 方法就够了。
func scanRelations(t reflect.Type, m *meta) {
	pt := reflect.PointerTo(t)

	for i := range pt.NumMethod() {
		method := pt.Method(i)
		ft := method.Type

		if ft.NumIn() != 1 || ft.NumOut() != 1 {
			continue
		}
		if !ft.Out(0).Implements(preloaderType) {
			continue
		}
		m.Relations[snake(method.Name)] = i
	}
}

// hasSoftDelete 报告该模型是否支持软删除。
func (m *meta) hasSoftDelete() bool { return m.SoftBaseIndex >= 0 }

// softField 返回模型里 SoftDeletes 字段的可写指针。
func (m *meta) softField(rv reflect.Value) *SoftDeletes {
	if m.SoftBaseIndex < 0 {
		return nil
	}
	sd, _ := rv.Field(m.SoftBaseIndex).Addr().Interface().(*SoftDeletes)
	return sd
}

// snake 把 Go 命名转成表字段命名。
//
//	UserProfile → user_profile
//	UserID      → user_id
func snake(s string) string {
	if s == "" {
		return ""
	}
	runes := []rune(s)
	var b strings.Builder
	b.Grow(len(s) + 4)

	for i, r := range runes {
		if !unicode.IsUpper(r) {
			b.WriteRune(r)
			continue
		}
		if i > 0 {
			prev := runes[i-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				b.WriteByte('_')
			}
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}
