package apps

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
)

// Compression is an internal SQLite detail. APIs always exchange normal JSON.
func compressJSON(raw []byte) ([]byte, error) {
	var packed bytes.Buffer
	writer, err := gzip.NewWriterLevel(&packed, gzip.BestSpeed)
	if err != nil {
		return nil, err
	}
	_, writeErr := writer.Write(raw)
	if err = errors.Join(writeErr, writer.Close()); err != nil {
		return nil, err
	}
	return packed.Bytes(), nil
}
func decompressJSON(packed []byte, limit int) (json.RawMessage, error) {
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	raw, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > limit {
		return nil, ErrInvalid
	}
	return json.RawMessage(raw), nil
}
