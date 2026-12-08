package artifacts

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFramesNameTheSessionAndItsProject(t *testing.T) {
	list := listFrame("/proj", "c-1")
	if list["type"] != "list_artifacts" || list["project_dir"] != "/proj" || list["id"] != "c-1" {
		t.Fatalf("unexpected list frame %v", list)
	}
	pull := pullFrame("/proj", "c-1", "shot.png")
	if pull["type"] != "read_artifact" || pull["name"] != "shot.png" || pull["id"] != "c-1" {
		t.Fatalf("unexpected pull frame %v", pull)
	}
}

func TestPushFrameCarriesTheFileBase64(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.pdf")
	_ = os.WriteFile(path, []byte("pdf-bytes"), 0o600)
	frame, err := pushFrame("/proj", "c-1", path, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if frame["type"] != "write_download" || frame["name"] != "report.pdf" || frame["data"] != base64.StdEncoding.EncodeToString([]byte("pdf-bytes")) {
		t.Fatalf("unexpected push frame %v", frame)
	}
}

func TestPushFrameRefusesAnOversizedFileNamingTheCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.bin")
	_ = os.WriteFile(path, make([]byte, 11), 0o600)
	_, err := pushFrame("/proj", "c-1", path, 10)
	if err == nil || !strings.Contains(err.Error(), "11B") || !strings.Contains(err.Error(), "daemon.max_download_mb") {
		t.Fatalf("the refusal must name the size and the cap, got %v", err)
	}
	if _, err := pushFrame("/proj", "c-1", filepath.Dir(path), 10); err == nil {
		t.Fatal("a folder must be refused")
	}
}

func TestSavePathDefaultsToTheDownloadsFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir, name := savePath("", "report.pdf")
	if dir != filepath.Join(home, ".infer", "artifacts", "downloads") || name != "report.pdf" {
		t.Fatalf("got %q %q", dir, name)
	}
	folder := t.TempDir()
	if dir, name = savePath(folder, "report.pdf"); dir != folder || name != "report.pdf" {
		t.Fatalf("an existing folder must take the file by name, got %q %q", dir, name)
	}
	if dir, name = savePath(filepath.Join(folder, "renamed.pdf"), "report.pdf"); dir != folder || name != "renamed.pdf" {
		t.Fatalf("a file path must rename the file, got %q %q", dir, name)
	}
}
