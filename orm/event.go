package orm

// 模型事件对应 ThinkPHP 的 10 个钩子。
//
// 实现方式是「接口」而不是「注册回调」：Go 的接口在编译期就能校验签名，
// 写错方法名会立刻发现，而注册式要等到运行期才会静默失效。
//
//	type User struct {
//	    orm.Base
//	    ID int64 `db:"id" pk:"true"`
//	}
//
//	func (u *User) BeforeInsert() error {
//	    if u.Name == "" { return errors.New("name required") }
//	    return nil
//	}
//
// 事件返回 error 会中断操作（插入/更新/删除都不会执行）。

// BeforeWriter 在写入（插入或更新）之前触发，对应 before_write。
type BeforeWriter interface{ BeforeWrite() error }

// AfterWriter 在写入完成之后触发，对应 after_write。
type AfterWriter interface{ AfterWrite() error }

// BeforeInserter 在插入之前触发，对应 before_insert。
type BeforeInserter interface{ BeforeInsert() error }

// AfterInserter 在插入之后触发，对应 after_insert。
type AfterInserter interface{ AfterInsert() error }

// BeforeUpdater 在更新之前触发，对应 before_update。
type BeforeUpdater interface{ BeforeUpdate() error }

// AfterUpdater 在更新之后触发，对应 after_update。
type AfterUpdater interface{ AfterUpdate() error }

// BeforeDeleter 在删除之前触发，对应 before_delete。
type BeforeDeleter interface{ BeforeDelete() error }

// AfterDeleter 在删除之后触发，对应 after_delete。
type AfterDeleter interface{ AfterDelete() error }

// BeforeRestorer 在恢复之前触发，对应 before_restore。
type BeforeRestorer interface{ BeforeRestore() error }

// AfterRestorer 在恢复之后触发，对应 after_restore。
type AfterRestorer interface{ AfterRestore() error }

// ── 触发helper（owner 为指向模型的指针）──────────────────────────────

func fireBeforeWrite(owner any) error {
	if h, ok := owner.(BeforeWriter); ok {
		return h.BeforeWrite()
	}
	return nil
}

func fireAfterWrite(owner any) error {
	if h, ok := owner.(AfterWriter); ok {
		return h.AfterWrite()
	}
	return nil
}

func fireBeforeInsert(owner any) error {
	if h, ok := owner.(BeforeInserter); ok {
		return h.BeforeInsert()
	}
	return nil
}

func fireAfterInsert(owner any) error {
	if h, ok := owner.(AfterInserter); ok {
		return h.AfterInsert()
	}
	return nil
}

func fireBeforeUpdate(owner any) error {
	if h, ok := owner.(BeforeUpdater); ok {
		return h.BeforeUpdate()
	}
	return nil
}

func fireAfterUpdate(owner any) error {
	if h, ok := owner.(AfterUpdater); ok {
		return h.AfterUpdate()
	}
	return nil
}

func fireBeforeDelete(owner any) error {
	if h, ok := owner.(BeforeDeleter); ok {
		return h.BeforeDelete()
	}
	return nil
}

func fireAfterDelete(owner any) error {
	if h, ok := owner.(AfterDeleter); ok {
		return h.AfterDelete()
	}
	return nil
}

func fireBeforeRestore(owner any) error {
	if h, ok := owner.(BeforeRestorer); ok {
		return h.BeforeRestore()
	}
	return nil
}

func fireAfterRestore(owner any) error {
	if h, ok := owner.(AfterRestorer); ok {
		return h.AfterRestore()
	}
	return nil
}
