package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Each invocation owns a fresh PostgreSQL cluster, with no inherited DSN.
type cluster struct {
	dir, port, password string
}

func secret() string {
	bytes := make([]byte, 32)
	rand.Read(bytes)
	return hex.EncodeToString(bytes)
}

func (c cluster) pg(name string, args ...string) error {
	cmd := exec.Command(filepath.Join(os.Getenv("DEMO_PG_BIN"), name), args...)
	if lib := os.Getenv("DEMO_PG_LIB"); lib != "" {
		cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+lib)
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w\n%s", name, err, output)
	}
	if name == "initdb" && len(args) == 1 && !strings.Contains(string(output), "PostgreSQL) 17.") {
		return errors.New("需要 PostgreSQL 17")
	}
	return nil
}

func startCluster(root string) (cluster, error) {
	c := cluster{dir: filepath.Join(root, "data"), password: secret()}
	if err := c.pg("initdb", "--version"); err != nil {
		return c, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return c, err
	}
	c.port = strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	if err = listener.Close(); err != nil {
		return c, err
	}
	pwfile := filepath.Join(root, "init.pw")
	if err = os.WriteFile(pwfile, []byte(c.password+"\n"), 0600); err != nil {
		return c, err
	}
	defer os.Remove(pwfile)
	if err = c.pg("initdb", "-D", c.dir, "--no-locale", "-E", "UTF8", "-U", "demo_owner", "--auth=scram-sha-256", "--pwfile="+pwfile, "--no-sync"); err != nil {
		return c, err
	}
	options := "-h 127.0.0.1 -p " + c.port + " -c unix_socket_directories= -c fsync=off -c full_page_writes=off -c synchronous_commit=off"
	return c, c.pg("pg_ctl", "-D", c.dir, "-l", filepath.Join(root, "postgres.log"), "-o", options, "-w", "start")
}

func (c cluster) cleanup(root string) error {
	if _, err := os.Stat(filepath.Join(c.dir, "postmaster.pid")); err == nil {
		if err = c.pg("pg_ctl", "-D", c.dir, "-m", "fast", "-w", "stop"); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// root is the directory returned by MkdirTemp, never a command argument.
	return os.RemoveAll(root)
}
