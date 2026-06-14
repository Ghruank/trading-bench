package pipeline

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// binaryNames are the executable names a "binary" submission may use, in
// priority order. The archive is expected to contain a single pre-compiled
// executable; if it is not named one of these but is the only regular file in
// the archive, that file is used as a fallback.
var binaryNames = []string{"submission", "main"}

// prepareBinary handles the "binary" language: instead of compiling in a build
// container, it locates the pre-compiled executable extracted from the archive
// (in srcDir) and copies it to {outputDir}/solution with the executable bit set.
// That is the exact path and shape the build path produces, so the gVisor runner
// step that follows is byte-for-byte identical for built and pre-compiled
// submissions.
func prepareBinary(srcDir, outputDir string) error {
	src, err := locateBinary(srcDir)
	if err != nil {
		return err
	}
	dst := filepath.Join(outputDir, "solution")
	if err := copyExecutable(src, dst); err != nil {
		return fmt.Errorf("copy binary to output: %w", err)
	}
	return nil
}

// locateBinary finds the executable inside srcDir: one of binaryNames, or — when
// none of those exist — the sole regular file if the archive contains exactly
// one.
func locateBinary(srcDir string) (string, error) {
	for _, name := range binaryNames {
		p := filepath.Join(srcDir, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p, nil
		}
	}

	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return "", fmt.Errorf("read submission dir: %w", err)
	}
	var regular []string
	for _, e := range entries {
		if e.Type().IsRegular() {
			regular = append(regular, e.Name())
		}
	}
	if len(regular) == 1 {
		return filepath.Join(srcDir, regular[0]), nil
	}
	return "", fmt.Errorf(
		"binary submission must contain an executable named %q or %q (or a single file); found %d files",
		binaryNames[0], binaryNames[1], len(regular),
	)
}

// copyExecutable streams src to dst and marks it executable. The explicit chmod
// is needed because the OpenFile mode is masked by the process umask.
func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(dst, 0o755)
}
