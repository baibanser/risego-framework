// Command depcheck 强制检查包依赖方向。
//
//	go run ./tools/depcheck        # 有违规时退出码 1
//
// 这是规划文档 §7.1「依赖规则（CI 强制检查）」的兑现——之前这条只写在
// 文档里，CI 实际只跑了 vet/staticcheck/doccheck，规划承诺没有落地的
// 门禁（架构评审 AR4）。两条规则：
//
// 规则一（根包 fan-in 白名单）：根包是 composition hub，它必然被大量
// 配套包依赖，这是设计使然；但「谁可以依赖根包」必须是封闭清单，新包
// 依赖根包必须先改这里，否则分层会静默腐化（能力层反向抓住门面层）。
//
// 规则二（底层纯净）：db 是最底层，只依赖标准库；它若开始 import 本
// 模块其他包，整条依赖链都会被拖住。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const modulePath = "github.com/baibanser/risego-framework"

// rootFanInWhitelist 允许依赖根包的框架内包（精确路径）。
// 新增成员的准入标准：这个包的功能必须「围绕 App/Context 组装」才说得通，
// 纯能力（能独立描述的）一律不准依赖根包。
var rootFanInWhitelist = map[string]string{
	"exception":     "调试错误页需要渲染 App 与请求信息",
	"trace":         "Trace 面板作为中间件挂载在 App 请求链路上",
	"console":       "CLI 命令内核需要操作 App 与配置",
	"risetest":      "测试装配工具，必须能组装完整应用",
	"http/csrf":     "扩展中间件，通过 App 挂载并复用 Context 的令牌注入",
	"http/pprof":    "扩展中间件，通过 App 挂载",
	"http/reqcache": "扩展中间件，通过 App 挂载并复用缓存收尾钩子",
}

// rootFanInPrefixes 允许依赖根包的路径前缀（本仓库内的应用层产物）。
var rootFanInPrefixes = []string{
	"cmd/",      // CLI 入口是应用层
	"examples/", // 示例应用
	"spikes/",   // 形态验证程序
	"scaffold/", // 脚手架模板（生成应用层代码）
}

func main() {
	pkgs := listPackages()
	bad := 0

	for _, p := range pkgs {
		if p.ImportPath == modulePath {
			continue // 根包自身不检查 fan-in
		}
		for _, imp := range p.Imports {
			if imp != modulePath {
				continue
			}
			if allowed(p.ImportPath) {
				continue
			}
			fmt.Printf("✗ %s import 根包（不在白名单）\n", p.ImportPath)
			bad++
		}
	}

	// 规则二：db 层纯净
	for _, p := range pkgs {
		if p.ImportPath != modulePath+"/db" {
			continue
		}
		for _, imp := range p.Imports {
			if strings.HasPrefix(imp, modulePath) {
				fmt.Printf("✗ db 是最底层，不得 import 本模块包：%s\n", imp)
				bad++
			}
		}
	}

	if bad > 0 {
		fmt.Printf("\n共 %d 处依赖方向违规。\n", bad)
		fmt.Println("若属正当依赖，请把包加入 tools/depcheck/main.go 的白名单并写明理由。")
		os.Exit(1)
	}
	fmt.Println("依赖方向检查通过。")
}

func allowed(importPath string) bool {
	rel := strings.TrimPrefix(importPath, modulePath+"/")
	if _, ok := rootFanInWhitelist[rel]; ok {
		return true
	}
	for _, prefix := range rootFanInPrefixes {
		if strings.HasPrefix(rel, prefix) {
			return true
		}
	}
	return false
}

func listPackages() []goPackage {
	out, err := exec.Command("go", "list", "-json", "./...").Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "go list 失败：", err)
		os.Exit(1)
	}
	var pkgs []goPackage
	dec := json.NewDecoder(strings.NewReader(string(out)))
	for dec.More() {
		var p goPackage
		if err := dec.Decode(&p); err != nil {
			fmt.Fprintln(os.Stderr, "解析 go list 输出失败：", err)
			os.Exit(1)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

type goPackage struct {
	ImportPath string
	Imports    []string
}
