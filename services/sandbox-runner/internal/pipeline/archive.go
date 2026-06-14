package pipeline

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// extractArchive detects whether archivePath is a ZIP or gzip-tar and extracts
// it into destDir. It guards against path-traversal (zip-slip) attacks.
func extractArchive(archivePath, destDir string) error {
	magic, err := readMagicBytes(archivePath)
	if err != nil {
		return fmt.Errorf("reading magic bytes: %w", err)
	}
	switch {
	case isZIP(magic):
		return extractZIP(archivePath, destDir)
	case isGZIP(magic):
		return extractTarGZ(archivePath, destDir)
	default:
		return errors.New("unsupported archive: expected ZIP or gzip-compressed tar")
	}
}

func readMagicBytes(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, 4)
	n, err := f.Read(buf)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return buf[:n], nil
}

func isZIP(b []byte) bool  { return len(b) >= 4 && b[0] == 0x50 && b[1] == 0x4B && b[2] == 0x03 && b[3] == 0x04 }
func isGZIP(b []byte) bool { return len(b) >= 2 && b[0] == 0x1F && b[1] == 0x8B }

// ── ZIP ───────────────────────────────────────────────────────────────────────

func extractZIP(archivePath, destDir string) error {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	defer r.Close()

	for _, f := range r.File {
		if err = extractZIPEntry(f, destDir); err != nil {
			return err
		}
	}
	return nil
}

func extractZIPEntry(f *zip.File, destDir string) error {
	target, err := safeJoin(destDir, f.Name)
	if err != nil {
		return err
	}

	if f.FileInfo().IsDir() {
		return os.MkdirAll(target, 0o755)
	}

	if err = os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}

	rc, err := f.Open()
	if err != nil {
		return fmt.Errorf("open zip entry %q: %w", f.Name, err)
	}
	defer rc.Close()

	dst, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, f.Mode())
	if err != nil {
		return fmt.Errorf("create %q: %w", target, err)
	}
	defer dst.Close()

	_, err = io.Copy(dst, rc)
	return err
}

// ── tar.gz ────────────────────────────────────────────────────────────────────

func extractTarGZ(archivePath, destDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("gzip reader: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("tar next: %w", err)
		}
		if err = extractTarEntry(hdr, tr, destDir); err != nil {
			return err
		}
	}
	return nil
}

func extractTarEntry(hdr *tar.Header, r io.Reader, destDir string) error {
	target, err := safeJoin(destDir, hdr.Name)
	if err != nil {
		return err
	}

	switch hdr.Typeflag {
	case tar.TypeDir:
		return os.MkdirAll(target, 0o755)
	case tar.TypeReg, tar.TypeRegA:
		if err = os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		dst, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, hdr.FileInfo().Mode())
		if err != nil {
			return fmt.Errorf("create %q: %w", target, err)
		}
		defer dst.Close()
		_, err = io.Copy(dst, r)
		return err
	default:
		// Skip symlinks, devices, etc. — contestant code should not include them.
		return nil
	}
}

// safeJoin guards against path-traversal (zip-slip) attacks: any entry whose
// resolved path does not sit under destDir is rejected.
func safeJoin(base, relPath string) (string, error) {
	target := filepath.Join(base, filepath.Clean("/"+relPath))
	if !strings.HasPrefix(target, filepath.Clean(base)+string(os.PathSeparator)) &&
		target != filepath.Clean(base) {
		return "", fmt.Errorf("zip-slip: path %q escapes destination", relPath)
	}
	return target, nil
}
