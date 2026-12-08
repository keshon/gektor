package release

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func localDistribution(ctx context.Context, src source, target string, files []string, log io.Writer) ([]string, error) {
	out := filepath.Join(src.root, "dist")
	name := "gektor-" + target
	stage, err := os.MkdirTemp(out, ".stage-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage) // Private workspace for the payload and ZIP.
	payload := filepath.Join(stage, name)
	err = os.Mkdir(payload, 0755)
	if err != nil {
		return nil, err
	}
	err = buildPayload(ctx, src, payload, target, files, log)
	if err != nil {
		return nil, err
	}
	zipName := name + ".zip"
	err = writeLocalZIP(payload, name, filepath.Join(stage, zipName))
	if err != nil {
		return nil, err
	}
	err = ctx.Err()
	if err != nil {
		return nil, err
	}
	destination := filepath.Join(out, name)
	err = publishDirectory(payload, destination)
	if err != nil {
		return nil, err
	}
	outputs := []string{destination}
	for _, filename := range []string{zipName, zipName + ".sha256"} {
		path := filepath.Join(out, filename)
		err = os.Rename(filepath.Join(stage, filename), path)
		if err != nil {
			return nil, err
		}
		outputs = append(outputs, path)
	}
	return outputs, nil
}

func writeLocalZIP(directory, name, destination string) error {
	temporary, err := os.CreateTemp(filepath.Dir(destination), ".archive-*.zip")
	if err != nil {
		return err
	}
	tempName := temporary.Name()
	defer func() { _ = os.Remove(tempName) }() // Completed archives are renamed out of this path.
	writer := zip.NewWriter(temporary)
	err = filepath.WalkDir(directory, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == directory {
			return nil
		}
		return archiveFile(writer, directory, name, path)
	})
	closeErr := writer.Close()
	fileErr := temporary.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if fileErr != nil {
		return fileErr
	}
	err = verifyLocalZIP(tempName, directory, name)
	if err != nil {
		return err
	}
	digest, err := fileDigest(tempName)
	if err != nil {
		return err
	}
	checksum := fmt.Sprintf("%x  %s\n", digest, filepath.Base(destination))
	err = os.Rename(tempName, destination)
	if err != nil {
		return err
	}
	return os.WriteFile(destination+".sha256", []byte(checksum), 0644)
}

func archiveFile(writer *zip.Writer, directory, name, path string) error {
	relative, err := filepath.Rel(directory, path)
	if err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return fmt.Errorf("archive payload must be a regular file: %s", path)
	}
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = name + "/" + filepath.ToSlash(relative)
	if info.IsDir() {
		header.Name += "/"
		header.SetMode(os.ModeDir | 0755)
		_, err = writer.CreateHeader(header)
		return err
	}
	header.Method = zip.Deflate
	mode := os.FileMode(0644)
	if strings.HasSuffix(relative, ".sh") || strings.HasSuffix(relative, ".exe") || !strings.Contains(relative, ".") {
		mode = 0755
	}
	header.SetMode(mode)
	member, err := writer.CreateHeader(header)
	if err != nil {
		return err
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = io.Copy(member, file)
	return err
}

func verifyLocalZIP(archive, directory, name string) error {
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }() // Read-only ZIP cleanup has no result to publish.
	seen := make(map[string]bool)
	for _, member := range reader.File {
		relative := strings.TrimPrefix(member.Name, name+"/")
		if relative == member.Name || !filepath.IsLocal(filepath.FromSlash(relative)) || seen[relative] {
			return fmt.Errorf("unexpected or duplicate archive path: %s", member.Name)
		}
		seen[relative] = true
		path := filepath.Join(directory, filepath.FromSlash(relative))
		if member.FileInfo().IsDir() {
			info, statErr := os.Stat(path)
			if statErr != nil {
				return statErr
			}
			if !info.IsDir() {
				return fmt.Errorf("archive directory differs: %s", member.Name)
			}
			continue
		}
		err = verifyLocalZIPMember(member, path)
		if err != nil {
			return err
		}
	}
	return filepath.WalkDir(directory, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil || path == directory {
			return walkErr
		}
		relative, relErr := filepath.Rel(directory, path)
		if relErr != nil {
			return relErr
		}
		key := filepath.ToSlash(relative)
		if entry.IsDir() {
			key += "/"
		}
		if !seen[key] {
			return fmt.Errorf("archive is missing %s", key)
		}
		return nil
	})
}

func verifyLocalZIPMember(member *zip.File, path string) error {
	stream, err := member.Open()
	if err != nil {
		return err
	}
	defer stream.Close()
	hash := sha256.New()
	_, err = io.Copy(hash, stream)
	if err != nil {
		return err
	}
	source, err := fileDigest(path)
	if err != nil {
		return err
	}
	if string(hash.Sum(nil)) != string(source[:]) {
		return fmt.Errorf("archive contents differ: %s", member.Name)
	}
	return nil
}
