package system

import (
	"context"
	"strings"
)

// ProcessCommands は、ps からすべてのプロセスのコマンドラインを読む。
func ProcessCommands(ctx context.Context, exec Executor) ([]string, error) {
	out, err := exec.Run(ctx, "ps", "-axww", "-o", "command=")
	if err != nil {
		return nil, err
	}
	var cmds []string
	for line := range strings.Lines(string(out)) {
		cmds = append(cmds, strings.TrimSpace(line))
	}
	return cmds, nil
}
