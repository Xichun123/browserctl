package main

import (
	"io"
	"os"

	"github.com/Xichun123/browserctl/internal/contract"
	"github.com/Xichun123/browserctl/internal/extensions"
	"github.com/Xichun123/browserctl/internal/host"
	"github.com/Xichun123/browserctl/internal/runner"
	"github.com/Xichun123/browserctl/internal/setup"
)

func readLimitedStdin() (string, error) {
	fi, err := os.Stdin.Stat()
	if err == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
		return "", contract.Usage("请传入参数或通过标准输入提供内容", "")
	}
	b, err := io.ReadAll(io.LimitReader(os.Stdin, 1024*1024+1))
	if err != nil {
		return "", contract.NewFailure("IO_ERROR", "读取标准输入失败", "")
	}
	if len(b) > 1024*1024 {
		return "", contract.Usage("标准输入超过 1 MiB 上限", "")
	}
	return string(b), nil
}

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "__host" {
		os.Exit(host.RunNativeHost(args[1:]))
	}
	if len(args) > 0 && args[0] == "__debug-host" {
		os.Exit(host.RunDebugHost(host.DebugHandlers{
			RunExtensions: extensions.RunCDPExtensions,
			RunPage:       runner.RunDebugPage,
		}))
	}

	req, env := runner.Execute(args, readLimitedStdin)
	maxBytes := contract.DefaultMaxBytes
	raw := false
	pretty := false
	if req != nil {
		maxBytes = req.MaxBytes
		raw = req.Raw
		pretty = req.Pretty
	}
	out, err := contract.EnforceBudget(env, maxBytes, raw, pretty, setup.RuntimeDir())
	if err != nil {
		fallback := contract.ErrorEnvelope("", err)
		out, _ = contract.EnforceBudget(fallback, contract.DefaultMaxBytes, false, false, setup.RuntimeDir())
		_, _ = os.Stdout.Write(out)
		os.Exit(contract.ExitFailure)
	}
	_, _ = os.Stdout.Write(out)
	os.Exit(env.ExitCode)
}
