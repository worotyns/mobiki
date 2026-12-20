package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func shellSyntaxOK(t *testing.T, shell, path string) {
	t.Helper()
	out, err := exec.Command(shell, "-n", path).CombinedOutput()
	if err != nil {
		t.Fatalf("%s -n %s failed: %v\n%s", shell, path, err, out)
	}
}

func TestReleaseWorkflowPinsActionsAndDisablesCredentialPersistence(t *testing.T) {
	root := repoRoot(t)
	workflow, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	pinnedUse := regexp.MustCompile(`^uses:\s+\S+@[0-9a-f]{40}(\s|$)`)
	uses := 0
	for i, line := range strings.Split(string(workflow), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "uses:") {
			continue
		}
		uses++
		if !pinnedUse.MatchString(trimmed) {
			t.Errorf("release.yml:%d action is not pinned to a full commit SHA: %s", i+1, trimmed)
		}
	}
	if uses == 0 {
		t.Fatal("release.yml has no action uses lines")
	}
	if got := strings.Count(string(workflow), "persist-credentials: false"); got < 2 {
		t.Errorf("release.yml persist-credentials: false count = %d, want at least 2 checkout jobs", got)
	}
	compose, err := os.ReadFile(filepath.Join(root, "docker-compose.git-backup.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(compose), "alpine/git:latest") {
		t.Error("docker-compose.git-backup.yml must not use the mutable alpine/git:latest tag")
	}
}

func TestBackupScriptsShellSyntax(t *testing.T) {
	root := repoRoot(t)
	for _, rel := range []string{"scripts/git-backup.sh", "scripts/backup-restic.sh"} {
		shellSyntaxOK(t, "bash", filepath.Join(root, rel))
	}
	for _, rel := range []string{
		"examples/fly.io/entrypoint.sh",
		"examples/fly.io/backup-cron.sh",
		"examples/fly.io/git-ctl.sh",
		"examples/fly.io/restic-ctl.sh",
		"examples/fly.io/restic-raw.sh",
		"examples/fly.io/run-scheduler.sh",
	} {
		shellSyntaxOK(t, "sh", filepath.Join(root, rel))
	}
}

func TestGitBackupRejectsCredentialURLAndShellInjection(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	script := filepath.Join(repoRoot(t), "scripts", "git-backup.sh")
	isolatedHome := t.TempDir()
	baseEnv := func(extra ...string) []string {
		env := append([]string{}, os.Environ()...)
		env = append(env,
			"HOME="+isolatedHome,
			"XDG_CONFIG_HOME="+isolatedHome,
			"GIT_CONFIG_NOSYSTEM=1",
			"GIT_TERMINAL_PROMPT=0",
		)
		return append(env, extra...)
	}

	t.Run("credential URL is rejected without leaking it", func(t *testing.T) {
		dataDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dataDir, "note.txt"), []byte("hello\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, remote := range []string{
			"https://user:supersecret@example.invalid/repo.git",
			"HTTPS://ghp_supersecret@example.invalid/repo.git",
		} {
			cmd := exec.Command("bash", script, "--data-dir", dataDir, "--branch", "main")
			cmd.Env = baseEnv("GIT_REMOTE_URL=" + remote)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("git-backup accepted credentials in URL: %s", out)
			}
			if strings.Contains(string(out), "supersecret") {
				t.Fatalf("git-backup logged embedded credential: %s", out)
			}
			if !strings.Contains(string(out), "must not embed credentials") {
				t.Fatalf("unexpected error output: %s", out)
			}
		}
	})

	t.Run("control characters in environment values are rejected", func(t *testing.T) {
		dataDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dataDir, "note.txt"), []byte("hello\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", script, "--data-dir", dataDir, "--branch", "main")
		cmd.Env = baseEnv("GIT_USER_NAME=Alice\n[user]\nname = Evil")
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("git-backup accepted a control character in GIT_USER_NAME: %s", out)
		}
		if !strings.Contains(string(out), "must not contain control characters") {
			t.Fatalf("unexpected error output: %s", out)
		}
	})

	t.Run("branch env cannot execute shell", func(t *testing.T) {
		dataDir := t.TempDir()
		marker := filepath.Join(t.TempDir(), "pwned")
		if err := os.WriteFile(filepath.Join(dataDir, "note.txt"), []byte("hello\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", script, "--data-dir", dataDir)
		cmd.Env = baseEnv(
			"GIT_BRANCH=main; touch "+marker,
			"GIT_REMOTE_URL="+t.TempDir(),
		)
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Fatalf("invalid branch accepted: %s", out)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("branch value executed shell command: %v", err)
		}
	})

	t.Run("hostile user name, key path and branch values stay literal", func(t *testing.T) {
		marker := filepath.Join(t.TempDir(), "pwned")
		bare := filepath.Join(t.TempDir(), "remote.git")
		if out, err := exec.Command("git", "init", "--bare", "-q", bare).CombinedOutput(); err != nil {
			t.Fatalf("git init bare: %v\n%s", err, out)
		}
		dataDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dataDir, "note.txt"), []byte("backup me\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		keyPath := filepath.Join(t.TempDir(), "id 'key")
		if err := os.WriteFile(keyPath, []byte("dummy-key\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", script, "--data-dir", dataDir, "--branch", "main")
		cmd.Env = baseEnv(
			"GIT_REMOTE_URL="+bare,
			"GIT_USER_NAME=Alice; touch "+marker,
			"GIT_USER_EMAIL=bob@example.com; touch "+marker,
			"GIT_SSH_KEY_FILE="+keyPath,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git-backup failed with literal values: %v\n%s", err, out)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("environment value executed shell command: %v", err)
		}
		if out, err := exec.Command("git", "-C", bare, "rev-parse", "--verify", "refs/heads/main").CombinedOutput(); err != nil {
			t.Fatalf("backup was not pushed: %v\n%s", err, out)
		}
	})
}

func writeFakeRestic(t *testing.T, logPath string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "restic")
	script := `#!/bin/sh
{
  printf 'CMD'
  for a in "$@"; do printf ' [%s]' "$a"; done
  printf '\n'
} >> "$FAKE_RESTIC_LOG"
exit 0
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBackupResticQuotesPathsAndProtectsPasswordFile(t *testing.T) {
	root := t.TempDir()
	// Root itself may sit below a symlink on macOS; the script resolves it
	// with pwd -P before building absolute backup targets.
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	dataDirName := "data dir"
	if err := os.MkdirAll(filepath.Join(root, dataDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, dataDirName, "page.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configName := "my config.json"
	if err := os.WriteFile(filepath.Join(root, configName), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pw := filepath.Join(t.TempDir(), "restic-password")
	if err := os.WriteFile(pw, []byte("correct horse battery staple\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(repoRoot(t), "scripts", "backup-restic.sh")

	t.Run("absolute targets are passed without shell expansion", func(t *testing.T) {
		logPath := filepath.Join(t.TempDir(), "restic.log")
		fake := writeFakeRestic(t, logPath)
		cmd := exec.Command("bash", script, "backup")
		cmd.Env = append(os.Environ(),
			"RESTIC_BIN="+fake,
			"FAKE_RESTIC_LOG="+logPath,
			"RESTIC_REPOSITORY=test-repo",
			"RESTIC_PASSWORD_FILE="+pw,
			"MOBIKI_ROOT="+root,
			"MOBIKI_DATA_DIR="+dataDirName,
			"MOBIKI_CONFIG_FILE="+configName,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("backup-restic failed: %v\n%s", err, out)
		}
		raw, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		log := string(raw)
		if strings.Contains(log, "correct horse") {
			t.Fatalf("password leaked into restic argv/log: %s", log)
		}
		wantDataTarget := "[" + filepath.Join(realRoot, dataDirName) + "]"
		wantConfigTarget := "[" + filepath.Join(realRoot, configName) + "]"
		if !strings.Contains(log, wantDataTarget) || !strings.Contains(log, wantConfigTarget) {
			t.Fatalf("restic targets are not absolute files (%q, %q):\n%s", wantDataTarget, wantConfigTarget, log)
		}
		if !strings.Contains(log, "CMD [backup]") || !strings.Contains(log, "CMD [forget]") || !strings.Contains(log, "CMD [check]") {
			t.Fatalf("expected backup/forget/check invocations:\n%s", log)
		}
	})

	t.Run("repository credentials are not logged", func(t *testing.T) {
		logPath := filepath.Join(t.TempDir(), "restic.log")
		fake := writeFakeRestic(t, logPath)
		cmd := exec.Command("bash", script, "backup")
		cmd.Env = append(os.Environ(),
			"RESTIC_BIN="+fake,
			"FAKE_RESTIC_LOG="+logPath,
			"RESTIC_REPOSITORY=https://user:supersecret@example.invalid/repo",
			"RESTIC_PASSWORD_FILE="+pw,
			"MOBIKI_ROOT="+root,
			"MOBIKI_DATA_DIR="+dataDirName,
			"MOBIKI_CONFIG_FILE=",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("backup-restic failed: %v\n%s", err, out)
		}
		if strings.Contains(string(out), "supersecret") {
			t.Fatalf("backup-restic logged repository credentials: %s", out)
		}
	})

	t.Run("option-like data dir stays an absolute target", func(t *testing.T) {
		optRoot := t.TempDir()
		realOptRoot, err := filepath.EvalSymlinks(optRoot)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(optRoot, "-danger"), 0o755); err != nil {
			t.Fatal(err)
		}
		logPath := filepath.Join(t.TempDir(), "restic.log")
		fake := writeFakeRestic(t, logPath)
		cmd := exec.Command("bash", script, "backup")
		cmd.Env = append(os.Environ(),
			"RESTIC_BIN="+fake,
			"FAKE_RESTIC_LOG="+logPath,
			"RESTIC_REPOSITORY=test-repo",
			"RESTIC_PASSWORD_FILE="+pw,
			"MOBIKI_ROOT="+optRoot,
			"MOBIKI_DATA_DIR=-danger",
			"MOBIKI_CONFIG_FILE=",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("backup-restic failed: %v\n%s", err, out)
		}
		raw, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		log := string(raw)
		if strings.Contains(log, "[-danger]") {
			t.Fatalf("data dir was passed as an option-like token: %s", log)
		}
		if !strings.Contains(log, "["+filepath.Join(realOptRoot, "-danger")+"]") {
			t.Fatalf("data dir was not passed as an absolute target: %s", log)
		}
	})

	t.Run("group/world readable password file is rejected", func(t *testing.T) {
		badPW := filepath.Join(t.TempDir(), "bad-password")
		if err := os.WriteFile(badPW, []byte("secret\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(badPW, 0o644); err != nil {
			t.Fatal(err)
		}
		logPath := filepath.Join(t.TempDir(), "restic.log")
		fake := writeFakeRestic(t, logPath)
		cmd := exec.Command("bash", script, "backup")
		cmd.Env = append(os.Environ(),
			"RESTIC_BIN="+fake,
			"FAKE_RESTIC_LOG="+logPath,
			"RESTIC_REPOSITORY=test-repo",
			"RESTIC_PASSWORD_FILE="+badPW,
			"MOBIKI_ROOT="+root,
			"MOBIKI_DATA_DIR="+dataDirName,
			"MOBIKI_CONFIG_FILE=",
		)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("backup-restic accepted mode 0644 password file: %s", out)
		}
		if !strings.Contains(string(out), "must be private") {
			t.Fatalf("unexpected error output: %s", out)
		}
		if raw, _ := os.ReadFile(logPath); len(raw) != 0 {
			t.Fatalf("restic was invoked despite unsafe password file: %s", raw)
		}
	})

	t.Run("control characters in host or tag are rejected", func(t *testing.T) {
		for _, envKey := range []string{"RESTIC_HOST", "RESTIC_TAG"} {
			logPath := filepath.Join(t.TempDir(), "restic.log")
			fake := writeFakeRestic(t, logPath)
			cmd := exec.Command("bash", script, "backup")
			cmd.Env = append(os.Environ(),
				"RESTIC_BIN="+fake,
				"FAKE_RESTIC_LOG="+logPath,
				"RESTIC_REPOSITORY=test-repo",
				"RESTIC_PASSWORD_FILE="+pw,
				envKey+"=evil\n--trailing",
				"MOBIKI_ROOT="+root,
				"MOBIKI_DATA_DIR="+dataDirName,
				"MOBIKI_CONFIG_FILE=",
			)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("backup-restic accepted control characters in %s: %s", envKey, out)
			}
			if !strings.Contains(string(out), "must not") {
				t.Fatalf("unexpected error output for %s: %s", envKey, out)
			}
			if raw, _ := os.ReadFile(logPath); len(raw) != 0 {
				t.Fatalf("restic was invoked despite unsafe %s: %s", envKey, raw)
			}
		}
	})
}
