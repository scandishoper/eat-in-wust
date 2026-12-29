package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

func (c cluster) test(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "go", "test", "-race", "-count=1", "-json", "./...")
	cmd.Env = append(os.Environ(), "DEMO_TEST_PGDATA="+c.dir, "DEMO_TEST_PORT="+c.port, "DEMO_TEST_PASSWORD="+c.password)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	stream := json.NewDecoder(stdout)
	passed := 0
	var skipped []string
	var diagnostics strings.Builder
	for {
		var event struct{ Action, Test, Output string }
		err = stream.Decode(&event)
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return err
		}
		if event.Action == "output" && !strings.HasPrefix(event.Output, "===") && !strings.Contains(event.Output, "--- PASS:") {
			diagnostics.WriteString(event.Output)
		}
		if event.Test == "" || strings.Contains(event.Test, "/") {
			continue
		}
		switch event.Action {
		case "pass":
			passed++
		case "skip":
			skipped = append(skipped, event.Test)
		}
	}
	if err = cmd.Wait(); err != nil {
		fmt.Fprint(os.Stderr, diagnostics.String())
		return err
	}
	fmt.Printf("Go 顶层测试通过 %d 项，跳过 %d 项。\n", passed, len(skipped))
	for _, test := range skipped {
		if test != "TestMediaMaximumImageMemory" && test != "TestMediaProcessRepeatedMaximumImage" {
			return fmt.Errorf("意外跳过测试 %s，请检查 PostgreSQL 和 ICU", test)
		}
	}
	if passed == 0 {
		return errors.New("未执行 Go 测试")
	}
	return nil
}
