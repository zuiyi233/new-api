package main

// 符号地图的契约测试：把生成物与代码的真实关系钉住。
//
// 该测试跑 scripts/symbol-map.go 的 --verify（语义档：符号存在性 + 手工镜像同步 +
// AGENTS.md 摘要块在位），行号漂移只警告不失败。它由 `make test` / CI 的 backend job
// 自动带到，无需任何人记得手动跑生成器。

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func repoRootFromCWD(t *testing.T) string {
	t.Helper()
	cwd, err := os.Getwd()
	require.NoError(t, err, "取当前工作目录")
	dir := cwd
	for {
		if b, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil &&
			strings.Contains(string(b), "module github.com/QuantumNous/new-api") {
			return dir
		}
		parent := filepath.Dir(dir)
		require.NotEqual(t, parent, dir, "从 %s 往上找不到仓库根 go.mod", cwd)
		dir = parent
	}
}

func TestSymbolMapVerify(t *testing.T) {
	root := repoRootFromCWD(t)
	cmd := exec.Command("go", "run", "scripts/symbol-map.go", "--verify")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	require.NoErrorf(t, err, "符号地图 --verify 未通过：\n%s", out)
	require.Contains(t, string(out), "--verify 通过", "verify 应给出通过结论：\n%s", out)
}
