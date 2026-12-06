package db

import (
	"fmt"
	"strings"
)

// Replace 插入或整体替换（对应 TP 的 insert($data, true)，即 MySQL 的
// REPLACE INTO）。
//
//	q.Table(conn, "user").Replace(map[string]any{
//	    "id": 7, "name": "张三", "status": 1,
//	}, "id")
//
// 各方言的落地形态不同，语义也有差异，迁移时必须知道：
//
//   - MySQL：原生 REPLACE INTO——冲突时整行删除重插，data 里没提供的
//     列会被重置为默认值（这是 REPLACE 的固有语义，不是框架偷懒）；
//
//   - PostgreSQL：没有 REPLACE 语句，翻译成
//     INSERT ... ON CONFLICT (pk) DO UPDATE SET col = EXCLUDED.col——
//     冲突时更新 data 里提供的列，**未提供的列保留旧值**。
//
//     若需要「未提供列也重置」的严格 REPLACE 语义，把那些列显式写进
//     data（或改用 OnConflict+DoUpdate 自己控制）。
//
// 冲突列的确定：已用 OnConflict 声明的优先；否则用 pk 参数。两者都
// 没有时退化为普通 INSERT——PG 的 ON CONFLICT 缺省目标是所有唯一索引，
// 误伤面太大，框架拒绝那样猜测；但「无冲突目标」时直接插入是安全的
// （新行本来就不冲突，唯一索引冲突会像普通插入一样报错）。
func (q *Query) Replace(data map[string]any, pk string) (int64, error) {
	if q.buildErr != nil {
		return 0, q.buildErr
	}
	if q.conn == nil {
		return 0, fmt.Errorf("db: connection is nil")
	}
	if len(data) == 0 {
		return 0, fmt.Errorf("db: replace data is empty")
	}

	switch q.grammar().Name() {
	case "mysql", "mariadb":
		return q.execReplaceMySQL(data)
	default:
		n, err := q.prepareReplacePG(data, pk)
		if err != nil {
			return 0, err
		}
		return n.InsertGetID(data, pk)
	}
}

// execReplaceMySQL 用原生 REPLACE INTO 执行。
func (q *Query) execReplaceMySQL(data map[string]any) (int64, error) {
	sql, args, err := q.buildReplaceMySQL(data)
	if err != nil {
		return 0, err
	}
	res, err := q.conn.Exec(q.ctxOr(), sql, args...)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertID()
	return id, nil
}

// prepareReplacePG 把 REPLACE 翻译成 PG 的 upsert 查询对象。
// 执行路径与 SQL 生成路径共用，保证两条路径永远不会分叉。
// 无冲突列来源时返回原查询（退化为普通 INSERT）。
func (q *Query) prepareReplacePG(data map[string]any, pk string) (*Query, error) {
	// 冲突列：显式声明的 OnConflict 优先
	var targets []string
	if q.conflict != nil && len(q.conflict.columns) > 0 {
		targets = q.conflict.columns
	} else if pk != "" {
		targets = []string{pk}
	} else {
		return q, nil
	}

	g := q.grammar()
	updates := make(map[string]any, len(data))
	for k := range data {
		skip := false
		for _, t := range targets {
			if k == t {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		// EXCLUDED 是 PG 的特殊表名，引用「冲突的那条待插入行」；
		// 列名经 QuoteIdent 引住，拼接内容不含任何用户输入。
		updates[k] = Raw("EXCLUDED." + g.QuoteIdent(k))
	}

	n := q.OnConflict(targets...)
	if len(updates) == 0 {
		n = n.DoNothing() // data 里只有冲突列本身，无事可做
	} else {
		n = n.DoUpdate(updates)
	}
	return n, nil
}

// buildReplaceMySQL 生成 REPLACE INTO 语句。
func (q *Query) buildReplaceMySQL(data map[string]any) (string, []any, error) {
	if q.table == "" {
		return "", nil, fmt.Errorf("db: table not set")
	}

	g := q.grammar()
	keys := sortedKeys(data)

	var cols, marks []string
	args := make([]any, 0, len(data))
	for _, k := range keys {
		if !ValidIdent(k) {
			return "", nil, fmt.Errorf("db: invalid column name %q in Replace", k)
		}
		cols = append(cols, g.QuoteIdent(k))
		args = append(args, data[k])
		marks = append(marks, g.Placeholder(len(args)))
	}

	sql := fmt.Sprintf("REPLACE INTO %s (%s) VALUES (%s)",
		g.QuoteIdent(q.table), strings.Join(cols, ", "), strings.Join(marks, ", "))
	return sql, args, nil
}

// ToReplaceSQL 返回 Replace 语句的 SQL 与参数（调试与测试用，不执行）。
//
// PG 形态是翻译后的 upsert；冲突列缺失时返回错误。
func (q *Query) ToReplaceSQL(data map[string]any, pk string) (string, []any, error) {
	switch q.grammar().Name() {
	case "mysql", "mariadb":
		return q.buildReplaceMySQL(data)
	default:
		n, err := q.prepareReplacePG(data, pk)
		if err != nil {
			return "", nil, err
		}
		var key string
		if pk != "" {
			key = pk
		}
		sql, args, _, err := n.buildInsert(data, key)
		if err != nil {
			return "", nil, err
		}
		return sql, args, nil
	}
}
