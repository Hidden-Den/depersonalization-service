package ziputil

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/yeka/zip"
)

var (
	ErrPasswordTooShort    = errors.New("пароль архива должен содержать не менее 4 символов")
	ErrPasswordInvalidChar = errors.New("пароль архива может содержать только символы латиницы, цифры и спецсимволы без пробелов")
)

// ValidateArchivePassword проверяет пароль архива на соответствие базовым требованиям:
// минимум 4 символа, только печатные символы ASCII (коды 33..126), без пробелов и кириллицы.
func ValidateArchivePassword(password string) error {
	p := strings.TrimSpace(password)
	if len(p) < 4 {
		return ErrPasswordTooShort
	}
	if len(password) != len(p) {
		// Содержит ведущие или замыкающие пробелы
		return ErrPasswordInvalidChar
	}

	for i := 0; i < len(password); i++ {
		b := password[i]
		// Проверяем печатные символы ASCII без пробела (пробел = 32)
		if b < 33 || b > 126 {
			return ErrPasswordInvalidChar
		}
	}
	return nil
}

// CreatePasswordZip упаковывает файл srcFilePath в защищённый паролем ZIP-архив destZipPath,
// используя универсальное шифрование PKWARE (zip.StandardEncryption / ZipCrypto).
// Внутри архива файл сохраняется под своим базовым именем (filepath.Base).
// Создание выполняется атомарно через временный файл .tmp с проверкой отмены контекста.
func CreatePasswordZip(ctx context.Context, srcFilePath, destZipPath, password string) error {
	return CreatePasswordZipWithName(ctx, srcFilePath, filepath.Base(srcFilePath), destZipPath, password)
}

// CreatePasswordZipWithName упаковывает файл srcFilePath в защищённый паролем ZIP-архив destZipPath,
// записывая файл в архив под именем entryName (или filepath.Base(srcFilePath), если entryName пуст).
func CreatePasswordZipWithName(ctx context.Context, srcFilePath, entryName, destZipPath, password string) (err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if filepath.Clean(srcFilePath) == filepath.Clean(destZipPath) {
		return errors.New("целевой путь архива не может совпадать с исходным файлом")
	}

	if err := ValidateArchivePassword(password); err != nil {
		return err
	}

	srcFile, err := os.Open(srcFilePath)
	if err != nil {
		return fmt.Errorf("не удалось открыть исходный файл для архивации: %w", err)
	}
	defer srcFile.Close()

	destDir := filepath.Dir(destZipPath)
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return fmt.Errorf("не удалось создать директорию архива: %w", err)
	}

	tmpFile, err := os.CreateTemp(destDir, ".dep-zip-*.tmp")
	if err != nil {
		return fmt.Errorf("не удалось создать временный файл архива: %w", err)
	}
	tmpZipPath := tmpFile.Name()

	cleanedUp := false
	cleanup := func() {
		if !cleanedUp {
			cleanedUp = true
			_ = tmpFile.Close()
			_ = os.Remove(tmpZipPath)
		}
	}
	defer cleanup()

	zipWriter := zip.NewWriter(tmpFile)

	if entryName == "" {
		entryName = filepath.Base(srcFilePath)
	}
	entryWriter, err := zipWriter.Encrypt(entryName, password, zip.StandardEncryption)
	if err != nil {
		return fmt.Errorf("не удалось инициализировать шифрование архива: %w", err)
	}

	buf := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := srcFile.Read(buf)
		if n > 0 {
			if _, writeErr := entryWriter.Write(buf[:n]); writeErr != nil {
				return fmt.Errorf("ошибка при записи файла в архив: %w", writeErr)
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return fmt.Errorf("ошибка при чтении файла для архива: %w", readErr)
		}
	}

	if err := zipWriter.Close(); err != nil {
		return fmt.Errorf("не удалось финализировать архив: %w", err)
	}

	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("не удалось закрыть временный файл архива: %w", err)
	}

	// Переименовываем временный файл в целевой архив
	if err := os.Rename(tmpZipPath, destZipPath); err != nil {
		return fmt.Errorf("не удалось сохранить итоговый архив: %w", err)
	}

	cleanedUp = true
	return nil
}
