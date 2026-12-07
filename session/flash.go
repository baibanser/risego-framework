package session

import "fmt"

// Flash 是一次性消息（对应 ThinkPHP 的 Session::flash / Laravel 的 flash）。
//
// 典型场景：表单提交后重定向到列表页，列表页显示「保存成功」。
// 这条消息只该出现一次——用户刷新页面就应消失。
//
//	s.Flash("success", "保存成功")
//	return c.Redirect("/user")
//
// 下一页：
//
//	msg := c.Session().GetFlash("success")   // 取到后立即删除
//	msgs := c.Session().AllFlash()           // 取出全部
//
// 实现要点：flash 值存在独立命名空间 `__flash` 里，并且要「取完即删」。
// 不能用「上次写入、这次标记删除」的双 phase 方案——那种方案在
// 用户不发起下一次请求时会永久残留。

// flashKey 是 flash 数据的存储键。
const flashKey = "__flash"

// flashData 返回当前的 flash 存储；不存在时创建。
func (s *Session) flashData() map[string]any {
	if s.data == nil {
		s.data = map[string]any{}
	}
	raw, ok := s.data[flashKey]
	if !ok {
		m := map[string]any{}
		s.data[flashKey] = m
		return m
	}
	if m, ok := raw.(map[string]any); ok {
		return m
	}
	// 被外部写成别的类型，重置而不是 panic
	m := map[string]any{}
	s.data[flashKey] = m
	return m
}

// Flash 写入一条一次性消息。
//
// 同名 key 会被覆盖——这正是想要的：连续两次操作只应看到最后一次的提示。
func (s *Session) Flash(key string, value any) {
	s.flashData()[key] = value
	s.dirty = true
}

// GetFlash 读取并删除一条一次性消息。不存在时返回 nil。
func (s *Session) GetFlash(key string) any {
	m := s.flashData()
	v, ok := m[key]
	if !ok {
		return nil
	}
	delete(m, key)
	s.dirty = true
	return v
}

// GetFlashString 读取一次性消息并转成字符串（表单提示最常用）。
func (s *Session) GetFlashString(key string) string {
	v := s.GetFlash(key)
	if v == nil {
		return ""
	}
	if str, ok := v.(string); ok {
		return str
	}
	return toString(v)
}

// HasFlash 判断是否存在某条一次性消息（不删除）。
func (s *Session) HasFlash(key string) bool {
	_, ok := s.flashData()[key]
	return ok
}

// AllFlash 取出全部一次性消息并清空。
func (s *Session) AllFlash() map[string]any {
	m := s.flashData()
	if len(m) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	s.data[flashKey] = map[string]any{}
	s.dirty = true
	return out
}

// Reflash 把已有的一次性消息保留到下一次请求（表单校验失败后回显）。
//
// 与 Laravel 的差异：本实现里 flash 数据留在 session 内直到被
// GetFlash/AllFlash 读走——「保留」是默认行为，所以 Reflash 只负责
// 标记 dirty 确保落盘。已被 GetFlash 读走的消息这里无法恢复
// （数据已删），需要回显请在读之前留副本，或用 HasFlash 判断后
// 不再调用 GetFlash。
func (s *Session) Reflash() {
	if _, ok := s.data[flashKey]; ok {
		s.dirty = true
	}
}

// ClearFlash 清空全部一次性消息（不读取）。
func (s *Session) ClearFlash() {
	s.data[flashKey] = map[string]any{}
	s.dirty = true
}

// toString 把任意值转成字符串，用于 GetFlashString。
func toString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	case error:
		return x.Error()
	default:
		return fmt.Sprint(v)
	}
}
