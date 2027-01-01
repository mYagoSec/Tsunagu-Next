package backup

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"

	"google.golang.org/protobuf/proto"

	"tsunagu/backend/internal/backup/mihonpb"
)

func WriteMihonFile(path string, b *mihonpb.Backup) error {
	data, err := proto.Marshal(b)
	if err != nil {
		return fmt.Errorf("marshal backup: %w", err)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	gw := gzip.NewWriter(f)
	_, err = gw.Write(data)
	if cerr := gw.Close(); err == nil {
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

const maxMihonBackupDecodedBytes = 1 << 30

func ReadMihonFile(path string) (*mihonpb.Backup, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > maxMihonBackupDecodedBytes {
		return nil, fmt.Errorf("backup exceeds the %d-byte size limit", maxMihonBackupDecodedBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxMihonBackupDecodedBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxMihonBackupDecodedBytes {
		return nil, fmt.Errorf("backup exceeds the %d-byte size limit", maxMihonBackupDecodedBytes)
	}
	return ReadMihonBytes(raw)
}

// ReadMihonBytes decodes an uploaded Mihon backup without writing it to disk.
// The decoded-size bound also limits gzip expansion during preview.
func ReadMihonBytes(raw []byte) (*mihonpb.Backup, error) {
	if int64(len(raw)) > maxMihonBackupDecodedBytes {
		return nil, fmt.Errorf("backup exceeds the %d-byte size limit", maxMihonBackupDecodedBytes)
	}
	data := raw
	if len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b {
		gr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("gzip: %w", err)
		}
		defer gr.Close()
		data, err = io.ReadAll(io.LimitReader(gr, maxMihonBackupDecodedBytes+1))
		if err != nil {
			return nil, fmt.Errorf("gzip read: %w", err)
		}
		if int64(len(data)) > maxMihonBackupDecodedBytes {
			return nil, fmt.Errorf("decompressed backup exceeds the %d-byte size limit", maxMihonBackupDecodedBytes)
		}
	}
	var b mihonpb.Backup
	if err := proto.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("decode backup: %w", err)
	}
	return &b, nil
}
