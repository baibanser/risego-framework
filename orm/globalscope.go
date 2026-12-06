package orm

import "fmt"

// 本文件实现全局查询范围（对应 ThinkPHP 的 protected $globalScope）。
//
// 模型声明 GlobalScopes() []string 后，所有查询自动应用这些范围：
//
//	func (u *User) GlobalScopes() []string { return []string{"active"} }
//	func (u *User) ScopeActive(q *orm.Model[User]) *orm.Model[User] {
//	    return q.Where("status", 1)
//	}
//
// 单次查询想跳过时：
//
//	orm.Of[User](conn).WithoutGlobalScopes().Select()
//
// 与显式 Scope() 的关系：全局范围先应用，显式范围在其后叠加；
// 范围方法本体与 ScopeXxx 完全一致，同一方法可两处复用。

// WithoutGlobalScopes 跳过本次查询的全局范围。
//
// 只对**尚未执行**的查询生效——查询执行后条件已生成 SQL，无法事后撤销。
func (m *Model[T]) WithoutGlobalScopes() *Model[T] {
	n := *m
	n.skipGlobal = true
	return &n
}

// prepareQuery 在执行 SQL 前做三件事：检查范围错误、应用全局范围、
// 再检查一次应用过程产生的错误。所有执行方法（Select/Find/Count/…）
// 都从这里拿真正的查询对象。
func (m *Model[T]) prepareQuery() (*Model[T], error) {
	if err := m.checkScopeErr(); err != nil {
		return nil, err
	}
	out := m.applyGlobalScopes()
	if err := out.checkScopeErr(); err != nil {
		return nil, err
	}
	return out, nil
}

// applyGlobalScopes 依次应用模型声明的全局范围。
//
// globalDone 防止重复应用：Paginate 内部会调 Count 和 Select，
// 若每次执行都叠加一遍，条件会重复（无害但难看）。
func (m *Model[T]) applyGlobalScopes() *Model[T] {
	if m.globalDone || m.skipGlobal {
		return m
	}
	names := m.meta.GlobalScopes
	if len(names) == 0 {
		return m
	}

	out := m
	for _, n := range names {
		next, err := applyScope(out, n, nil)
		if err != nil {
			e := *out
			e.scopeErr = fmt.Errorf("orm: global scope %q: %w", n, err)
			out = &e
			break
		}
		out = next
	}
	out.globalDone = true
	return out
}
