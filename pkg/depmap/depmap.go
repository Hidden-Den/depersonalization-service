package depmap

import (
	"bytes"
	"compress/zlib"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// MagicHeader is the 8-byte file identifier for .depmap containers.
	MagicHeader = "DEPMAP01"

	// SaltSize is the size in bytes of the random salt for PBKDF2.
	SaltSize = 16

	// NonceSize is the standard 12-byte nonce for AES-GCM.
	NonceSize = 12

	// TagSize is the 16-byte authentication tag produced by AES-GCM.
	TagSize = 16

	// HeaderSize is the fixed size before ciphertext (magic + salt + nonce).
	HeaderSize = len(MagicHeader) + SaltSize + NonceSize

	// MinFileSize is the minimum valid file size (header + GCM tag).
	MinFileSize = HeaderSize + TagSize

	// PBKDF2Iterations is the iteration count for key derivation.
	PBKDF2Iterations = 100000

	// KeySize is the 256-bit AES key size (32 bytes).
	KeySize = 32

	// MaxDecompressedSize is the maximum allowed uncompressed .depmap JSON payload (2 GiB).
	MaxDecompressedSize = 2 * 1024 * 1024 * 1024
)

var maxDecompressedSize int64 = MaxDecompressedSize
var renameFile = os.Rename

var (
	// ErrInvalidFormat indicates that the file is not a valid .depmap container.
	ErrInvalidFormat = errors.New("invalid .depmap file format")

	// ErrAuthenticationFailed indicates that decryption or GCM verification failed.
	ErrAuthenticationFailed = errors.New("authentication failed: incorrect password or corrupted file")

	// ErrFileTooShort indicates that the file is too small to contain valid metadata.
	ErrFileTooShort = errors.New("file is too short to be a valid .depmap file")

	// ErrEmptyPassword indicates that a password was not provided for saving.
	ErrEmptyPassword = errors.New("password cannot be empty: use SaveFileWithAutoPassword or provide a password")
)

// DepMap holds the key metadata and the token-to-original dictionary.
// Keys written before v1.21.1 also carry an "entities" copy of the mapping;
// it is ignored on load because "mapping" holds the same pairs.
type DepMap struct {
	Version          int               `json:"version"`
	CreatedAt        time.Time         `json:"created_at"`
	OriginalFileName string            `json:"original_file_name"`
	RecordsCount     int               `json:"records_count"`
	Mode             string            `json:"mode,omitempty"`
	Mapping          map[string]string `json:"mapping,omitempty"` // token -> original
	TargetHeaders    []string          `json:"target_headers,omitempty"`
	// DateValues keeps the exact machine-readable date (ODS office:date-value) of a date
	// cell, keyed by the anonymized cell text, so restore can give the cell its date back.
	DateValues map[string]string `json:"date_values,omitempty"`
}

// New creates a new DepMap initialized with version 1 and current UTC timestamp.
func New(originalFileName string) *DepMap {
	return &DepMap{
		Version:          1,
		CreatedAt:        time.Now().UTC(),
		OriginalFileName: originalFileName,
		RecordsCount:     0,
		Mapping:          make(map[string]string),
	}
}

// Put records a mapping between a token and the original value it replaced.
func (dm *DepMap) Put(token, original string) {
	if dm.Mapping == nil {
		dm.Mapping = make(map[string]string)
	}
	dm.Mapping[token] = original
	dm.RecordsCount = len(dm.Mapping)
}

// Get looks up the original value for a given token.
func (dm *DepMap) Get(token string) (string, bool) {
	if dm.Mapping == nil {
		return "", false
	}
	val, ok := dm.Mapping[token]
	return val, ok
}

// AddTargetHeader appends a header to TargetHeaders if not already present.
func (dm *DepMap) AddTargetHeader(header string) {
	h := strings.TrimSpace(header)
	if h == "" {
		return
	}
	for _, existing := range dm.TargetHeaders {
		if existing == h {
			return
		}
	}
	dm.TargetHeaders = append(dm.TargetHeaders, h)
}

// PutDateValue records the original machine-readable date value of a cell whose text became anonymized.
func (dm *DepMap) PutDateValue(anonymized, dateValue string) {
	if dm.DateValues == nil {
		dm.DateValues = make(map[string]string)
	}
	dm.DateValues[anonymized] = dateValue
}

// GetDateValue returns the original machine-readable date value recorded for anonymized cell text.
func (dm *DepMap) GetDateValue(anonymized string) (string, bool) {
	if dm.DateValues == nil {
		return "", false
	}
	v, ok := dm.DateValues[anonymized]
	return v, ok
}

// SaveFileWithAutoPassword serializes the DepMap to zlib-compressed JSON, encrypts it
// using an auto-generated random password if password is empty (or the provided password),
// and returns the effective password used.
func (dm *DepMap) SaveFileWithAutoPassword(path string, password string) (string, error) {
	effectivePassword := strings.TrimSpace(password)
	if effectivePassword == "" {
		generated, err := GenerateRandomPassword(16)
		if err != nil {
			return "", fmt.Errorf("failed to generate random password: %w", err)
		}
		effectivePassword = generated
	} else {
		if err := ValidatePassword(effectivePassword); err != nil {
			return "", err
		}
	}

	if err := dm.SaveFile(path, effectivePassword); err != nil {
		return "", err
	}
	return effectivePassword, nil
}

// SaveFile serializes the DepMap to zlib-compressed JSON, encrypts it with AES-256-GCM
// using a key derived via PBKDF2-HMAC-SHA256, and writes it to the specified path.
// If password is empty, ErrEmptyPassword is returned.
func (dm *DepMap) SaveFile(path string, password string) error {
	return dm.SaveFileWithProvider(path, password, DefaultCipherProvider)
}

// SaveFileWithProvider serializes the DepMap to zlib-compressed JSON, encrypts it with
// the specified CipherProvider, and writes it to the specified path.
func (dm *DepMap) SaveFileWithProvider(path string, password string, provider CipherProvider) error {
	if strings.TrimSpace(password) == "" {
		return ErrEmptyPassword
	}
	if provider == nil {
		provider = DefaultCipherProvider
	}

	dm.RecordsCount = len(dm.Mapping)

	jsonData, err := json.Marshal(dm)
	if err != nil {
		return fmt.Errorf("failed to marshal depmap: %w", err)
	}

	// Compress JSON with zlib
	var compressed bytes.Buffer
	zw, err := zlib.NewWriterLevel(&compressed, zlib.DefaultCompression)
	if err != nil {
		return fmt.Errorf("failed to initialize zlib writer: %w", err)
	}
	if _, err := zw.Write(jsonData); err != nil {
		_ = zw.Close()
		return fmt.Errorf("failed to compress depmap payload: %w", err)
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("failed to finalize zlib compression: %w", err)
	}

	salt, nonce, ciphertext, err := provider.Encrypt(compressed.Bytes(), password)
	if err != nil {
		return fmt.Errorf("failed to encrypt depmap payload: %w", err)
	}

	// Ensure destination directory exists
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", dir, err)
		}
	}

	// Write container to file: Magic(8) + Salt(16) + Nonce(12) + Ciphertext+Tag
	var buf bytes.Buffer
	buf.Grow(HeaderSize + len(ciphertext))
	buf.WriteString(MagicHeader)
	buf.Write(salt)
	buf.Write(nonce)
	buf.Write(ciphertext)

	// Write container atomically via sibling temp file
	targetDir := dir
	if targetDir == "" {
		targetDir = "."
	}
	tmpFile, err := os.CreateTemp(targetDir, ".depmap-*.tmp")
	if err != nil {
		return fmt.Errorf("failed to create temporary depmap file: %w", err)
	}
	tmpPath := tmpFile.Name()
	committed := false
	tmpClosed := false
	defer func() {
		if !committed {
			if !tmpClosed {
				_ = tmpFile.Close()
			}
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(buf.Bytes()); err != nil {
		return fmt.Errorf("failed to write depmap file: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		return fmt.Errorf("failed to sync depmap file: %w", err)
	}
	tmpClosed = true
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("failed to close depmap file: %w", err)
	}
	if err := os.Chmod(tmpPath, 0600); err != nil {
		return fmt.Errorf("failed to set depmap permissions: %w", err)
	}
	if err := renameFile(tmpPath, path); err != nil {
		return fmt.Errorf("failed to finalize depmap file: %w", err)
	}
	committed = true

	return nil
}

// LoadFile reads and decrypts a .depmap container from the specified path.
// The password is required: every key is encrypted with a user or generated password.
func LoadFile(path string, password string) (*DepMap, error) {
	return LoadFileWithProvider(path, password, DefaultCipherProvider)
}

// LoadFileWithProvider reads and decrypts a .depmap container using the specified CipherProvider.
func LoadFileWithProvider(path string, password string, provider CipherProvider) (*DepMap, error) {
	if provider == nil {
		provider = DefaultCipherProvider
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read depmap file: %w", err)
	}

	if len(data) < MinFileSize {
		return nil, ErrFileTooShort
	}

	if string(data[:len(MagicHeader)]) != MagicHeader {
		return nil, fmt.Errorf("%w: invalid magic signature", ErrInvalidFormat)
	}

	offset := len(MagicHeader)
	salt := data[offset : offset+SaltSize]
	offset += SaltSize

	nonce := data[offset : offset+NonceSize]
	offset += NonceSize

	ciphertext := data[offset:]

	if strings.TrimSpace(password) == "" {
		return nil, fmt.Errorf("%w: password is required", ErrAuthenticationFailed)
	}
	compressed, err := provider.Decrypt(salt, nonce, ciphertext, password)
	if err != nil {
		return nil, err
	}

	// Decompress payload
	zr, err := zlib.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("failed to initialize zlib decompression: %w", err)
	}
	defer zr.Close()

	jsonData, err := io.ReadAll(io.LimitReader(zr, maxDecompressedSize+1))
	if err != nil {
		return nil, fmt.Errorf("failed to decompress depmap payload: %w", err)
	}
	if int64(len(jsonData)) > maxDecompressedSize {
		return nil, fmt.Errorf("depmap payload exceeds maximum decompressed size (%d bytes)", maxDecompressedSize)
	}

	var dm DepMap
	if err := json.Unmarshal(jsonData, &dm); err != nil {
		return nil, fmt.Errorf("failed to parse depmap JSON payload: %w", err)
	}

	if dm.Mapping == nil {
		dm.Mapping = make(map[string]string)
	}

	return &dm, nil
}

// InspectKeyFile validates the header and structure of a .depmap file without requiring full decryption.
func InspectKeyFile(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return false, err
	}

	if fi.Size() < int64(MinFileSize) {
		return false, ErrFileTooShort
	}

	header := make([]byte, len(MagicHeader))
	if _, err := io.ReadFull(f, header); err != nil {
		return false, fmt.Errorf("failed to read magic header: %w", err)
	}

	if string(header) != MagicHeader {
		return false, fmt.Errorf("%w: unexpected magic header", ErrInvalidFormat)
	}

	return true, nil
}

// DerivePBKDF2Key implements RFC 2898 / RFC 8018 PBKDF2 with HMAC-SHA256.
func DerivePBKDF2Key(password, salt []byte, iter, keyLen int) []byte {
	hashLen := sha256.Size // 32
	numBlocks := (keyLen + hashLen - 1) / hashLen
	dk := make([]byte, 0, numBlocks*hashLen)

	h := hmac.New(sha256.New, password)
	var blockBytes [4]byte
	u := make([]byte, hashLen)
	t := make([]byte, hashLen)

	for block := 1; block <= numBlocks; block++ {
		binary.BigEndian.PutUint32(blockBytes[:], uint32(block))
		h.Reset()
		h.Write(salt)
		h.Write(blockBytes[:])
		u = h.Sum(u[:0])
		copy(t, u)

		for j := 1; j < iter; j++ {
			h.Reset()
			h.Write(u)
			u = h.Sum(u[:0])
			for k := 0; k < hashLen; k++ {
				t[k] ^= u[k]
			}
		}
		dk = append(dk, t...)
	}
	return dk[:keyLen]
}
