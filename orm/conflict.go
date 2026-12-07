package orm

// ── 冲突处理（对应 PostgreSQL 的 ON CONFLICT / MySQL 的 ON DUPLICATE KEY）──

// OnConflict 声明冲突判定列，配合 DoUpdate / DoNothing 使用。
//
//	// 命中唯一键则累加
//	orm.Of[Counter](conn).
//	    OnConflict("date", "channel").
//	    DoUpdate(map[string]any{"hits": db.Raw(`counter.hits + 1`)}).
//	    InsertMap(map[string]any{"date": d, "channel": ch, "hits": 1})
//
// 为什么不用「先查再插/更新」：并发下两个请求同时判定「不存在」，
// 一个插入失败或互相覆盖。ON CONFLICT 把判断与写入合成一条原子语句。
func (m *Model[T]) OnConflict(columns ...string) *Model[T] {
	n := *m
	n.q = m.q.OnConflict(columns...)
	return &n
}

// DoUpdate 冲突时更新指定列。
func (m *Model[T]) DoUpdate(data map[string]any) *Model[T] {
	n := *m
	n.q = m.q.DoUpdate(data)
	return &n
}

// DoNothing 冲突时不做任何事。
func (m *Model[T]) DoNothing() *Model[T] {
	n := *m
	n.q = m.q.DoNothing()
	return &n
}

// DoUpdateWhere 给 DO UPDATE 附加条件。
func (m *Model[T]) DoUpdateWhere(field, op string, value any) *Model[T] {
	n := *m
	n.q = m.q.DoUpdateWhere(field, op, value)
	return &n
}

// InsertMap 用原始 map 插入一行（不经过结构体映射）。
//
// 与 Create 的分工：Create 从结构体取值、自动填主键与时间戳；
// InsertMap 给需要精确控制列的场合（如 upsert 的累加表达式）。
//
// 写入前检查范围错误：scope 拼错名时静默执行会让排查无从下手。
func (m *Model[T]) InsertMap(data map[string]any) (int64, error) {
	if err := m.checkScopeErr(); err != nil {
		return 0, err
	}
	return m.q.Insert(data)
}

// InsertAllMap 批量插入。
func (m *Model[T]) InsertAllMap(rows []map[string]any) (int64, error) {
	if err := m.checkScopeErr(); err != nil {
		return 0, err
	}
	return m.q.InsertAll(rows)
}
