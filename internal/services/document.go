package services

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/oleoleg/project-manager/internal/db"
	"github.com/oleoleg/project-manager/internal/models"
)

var invalidFileChars = regexp.MustCompile(`[<>:"/\\|?*]`)

// BuildDocRelPath формирует относительный путь:
// - Не подписан: 2) Договор\Основной_договор\На_доработке\v1 Договор № 123_от 2026-11-22 draft.docx
// - Подписан:    2) Договор\Основной_договор\Договор № 123 от 2026-11-22 signed.pdf
func BuildDocRelPath(
	c *models.Contract,
	doc *models.ContractDocument,
	stage string,
	formType string,
	ext string,
	versionNum int,
) string {
	docFolder := "Основной договор"
	cleanDocNum := sanitizeFilename(doc.Number)
	switch doc.DocType {
	case "addendum":
		if cleanDocNum != "" {
			docFolder = "ДС " + cleanDocNum
		} else {
			docFolder = "Доп соглашения"
		}
	case "appendix":
		if cleanDocNum != "" {
			docFolder = "Приложение " + cleanDocNum
		} else {
			docFolder = "Приложения"
		}
	}

	var nameParts []string
	if stage != "signed" {
		nameParts = append(nameParts, fmt.Sprintf("v%d", versionNum))
	}
	if doc.DocType == "addendum" {
		if cleanDocNum != "" {
			nameParts = append(nameParts, "ДС "+cleanDocNum)
		} else {
			nameParts = append(nameParts, "ДС")
		}
		if doc.DocDate != nil {
			nameParts = append(nameParts, "от "+doc.DocDate.Format("2006-01-02"))
		}
	} else {
		nameParts = append(nameParts, "Договор")
		if c != nil {
			if num := sanitizeFilename(c.ContractNumber); num != "" {
				nameParts = append(nameParts, "№ "+num)
			}
			if c.ContractDate != nil {
				nameParts = append(nameParts, "от "+c.ContractDate.Format("2006-01-02"))
			}
		}
	}

	if stage == "signed" {
		nameParts = append(nameParts, "signed")
	} else {
		if formType == "" {
			formType = "draft"
		}
		nameParts = append(nameParts, sanitizeFilename(formType))
	}

	cleanExt := strings.TrimPrefix(ext, ".")
	fileName := strings.Join(nameParts, " ") + "." + cleanExt

	if stage == "signed" {
		return filepath.Join("2) Договор", docFolder, fileName)
	}
	return filepath.Join("2) Договор", docFolder, StageFolderName(stage), fileName)
}

// SaveFileToUNC записывает файл по UNC-пути.
func SaveFileToUNC(projectURL, relPath string, src io.Reader) (string, error) {
	if projectURL == "" {
		return "", fmt.Errorf("у договора не указан путь к папке проекта")
	}

	fullPath := filepath.Join(projectURL, relPath)
	dir := filepath.Dir(fullPath)

	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("не удалось создать директорию на сервере (%s): %w", dir, err)
	}

	_ = os.Chmod(fullPath, 0666)

	dst, err := os.Create(fullPath)
	if err != nil {
		return "", fmt.Errorf("не удалось создать файл на сервере (%s): %w", fullPath, err)
	}

	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		_ = os.Remove(fullPath)
		return "", fmt.Errorf("ошибка записи файла: %w", err)
	}
	if err := dst.Close(); err != nil {
		return "", err
	}

	return fullPath, nil
}

// CopyExistingFileToUNC копирует уже лежащий на сервере файл в архив версий с Read-Only.
func CopyExistingFileToUNC(projectURL, sourceUNCPath, relPath string) (string, error) {
	sourceUNCPath = strings.TrimSpace(sourceUNCPath)
	if !strings.HasPrefix(sourceUNCPath, `\\`) {
		return "", fmt.Errorf("выберите файл с сетевого сервера (путь должен начинаться с \\\\)")
	}

	srcFile, err := os.Open(sourceUNCPath)
	if err != nil {
		return "", fmt.Errorf("не удалось открыть исходный файл на сервере: %w", err)
	}
	defer srcFile.Close()

	return SaveFileToUNC(projectURL, relPath, srcFile)
}

// MoveFileOnUNC перемещает файл, сохраняя Read-Only.
func MoveFileOnUNC(projectURL, oldRelPath, newRelPath string) error {
	oldFull := filepath.Join(projectURL, oldRelPath)
	newFull := filepath.Join(projectURL, newRelPath)

	if oldFull == newFull {
		return nil
	}

	if _, err := os.Stat(oldFull); err != nil {
		return fmt.Errorf("исходный файл не найден (%s): %w", oldFull, err)
	}

	if err := os.MkdirAll(filepath.Dir(newFull), 0755); err != nil {
		return err
	}

	_ = os.Chmod(oldFull, 0666)
	_ = os.Chmod(newFull, 0666)

	if err := os.Rename(oldFull, newFull); err != nil {
		log.Printf("MoveFileOnUNC rename %s -> %s: %v", oldFull, newFull, err)
		f, openErr := os.Open(oldFull)
		if openErr != nil {
			_ = os.Chmod(oldFull, 0444)
			return err
		}
		_, saveErr := SaveFileToUNC(projectURL, newRelPath, f)
		f.Close()
		if saveErr != nil {
			_ = os.Chmod(oldFull, 0444)
			return saveErr
		}
		_ = os.Remove(oldFull)
		return nil
	}

	return nil
}

// MoveDirOnUNC переносит папку (файлы + вложенность) и удаляет старую.
func MoveDirOnUNC(projectURL, oldRelDir, newRelDir string) error {
	if projectURL == "" || oldRelDir == "" || newRelDir == "" {
		return nil
	}
	oldFull := filepath.Join(projectURL, oldRelDir)
	newFull := filepath.Join(projectURL, newRelDir)
	if oldFull == newFull {
		return nil
	}
	if _, err := os.Stat(oldFull); err != nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(newFull), 0755); err != nil {
		return err
	}
	if err := os.Rename(oldFull, newFull); err == nil {
		return nil
	}
	if err := CopyDirContentsOnUNC(projectURL, oldRelDir, newRelDir); err != nil {
		return err
	}
	RemoveDirOnUNC(projectURL, oldRelDir)
	return nil
}

// GenerateDocxFromTemplate формирует .docx из шаблона.
func GenerateDocxFromTemplate(templatePath, destFullPath string, replacements map[string]string) error {
	r, err := zip.OpenReader(templatePath)
	if err != nil {
		return fmt.Errorf("ошибка открытия шаблона docx: %w", err)
	}
	defer r.Close()

	if err := os.MkdirAll(filepath.Dir(destFullPath), 0755); err != nil {
		return fmt.Errorf("ошибка создания папки: %w", err)
	}

	_ = os.Chmod(destFullPath, 0666)
	outFile, err := os.Create(destFullPath)
	if err != nil {
		return fmt.Errorf("ошибка создания выходного docx: %w", err)
	}

	w := zip.NewWriter(outFile)
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			w.Close()
			outFile.Close()
			return err
		}
		content, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			w.Close()
			outFile.Close()
			return err
		}

		if strings.HasPrefix(f.Name, "word/") && strings.HasSuffix(f.Name, ".xml") {
			text := string(content)
			for placeholder, val := range replacements {
				text = strings.ReplaceAll(text, placeholder, xmlEscape(val))
			}
			content = []byte(text)
		}

		fw, err := w.Create(f.Name)
		if err != nil {
			w.Close()
			outFile.Close()
			return err
		}
		if _, err := io.Copy(fw, bytes.NewReader(content)); err != nil {
			w.Close()
			outFile.Close()
			return err
		}
	}

	if err := w.Close(); err != nil {
		outFile.Close()
		return err
	}
	if err := outFile.Close(); err != nil {
		return err
	}

	return nil
}

// sanitizeFilename очищает строку для использования в имени файла/папки:
//   - обрезает пробелы по краям;
//   - заменяет недопустимые в Windows символы [<>:"/\|?*] на '_';
//   - пробелы НЕ трогаем — они допустимы в именах файлов.
func sanitizeFilename(s string) string {
	s = strings.TrimSpace(s)
	return invalidFileChars.ReplaceAllString(s, "_")
}

func xmlEscape(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return r.Replace(s)
}

var (
	ErrDocTitleRequired      = errors.New("укажите наименование документа")
	ErrDocProjectURLRequired = errors.New("у договора не задан путь к папке проекта на сервере")
	ErrDocInvalidExt         = errors.New("допускаются только файлы PDF, DOC и DOCX")
	ErrDocTemplateRequired   = errors.New("выберите шаблон документа")
)

type DocumentService struct {
	repo         *db.DocumentRepo
	contractRepo *db.ContractRepo
	cpRepo       *db.CounterpartyRepo
	templatesDir func() string
}

func NewDocumentService(repo *db.DocumentRepo, contractRepo *db.ContractRepo, cpRepo *db.CounterpartyRepo, templatesDir func() string) *DocumentService {
	return &DocumentService{repo: repo, contractRepo: contractRepo, cpRepo: cpRepo, templatesDir: templatesDir}
}

func (s *DocumentService) ListByContract(ctx context.Context, contractID string) ([]models.ContractDocument, error) {
	return s.repo.ListByContract(ctx, contractID)
}

func (s *DocumentService) GetVersionByID(ctx context.Context, verID int64) (*models.DocumentVersion, error) {
	return s.repo.GetVersionByID(ctx, verID)
}

func (s *DocumentService) CreateDocument(ctx context.Context, d *models.ContractDocument) error {
	d.Title = strings.TrimSpace(d.Title)
	d.Number = strings.TrimSpace(d.Number)
	d.HolderInfo = strings.TrimSpace(d.HolderInfo)

	if d.DocType == "main" {
		exists, err := s.repo.HasMainDocument(ctx, d.ContractID)
		if err != nil {
			return err
		}
		if exists {
			return fmt.Errorf("основной договор по этому проекту уже создан (можно добавить только ДС)")
		}
		d.Title = "Основной договор"
	}

	if d.DocType == "addendum" {
		if d.Title == "" {
			return ErrDocTitleRequired
		}
	}

	if d.CurrentStage == "" {
		d.CurrentStage = "draft"
	}
	if d.CurrentForm == "" {
		d.CurrentForm = "draft"
	}

	return s.repo.CreateDocument(ctx, d)
}

// UploadVersion сохраняет новую версию файла документа.
// Порядок операций:
//  1. Проверяем договор и проект.
//  2. Вычисляем следующий номер версии.
//  3. Сохраняем файл новой версии в папку текущего этапа (или в корень, если документ подписан).
//  4. Копируем приложения из предыдущей версии (если пользователь не снял чекбокс) — ДО архивации.
//     Если чекбокс снят и документ подписан — старую "Приложения подписаны" переносим
//     в Архив\vPrev\Приложения, а для новой версии создаём пустую "Приложения подписаны".
//  5. Если документ подписан — вешаем Read-Only (0444) на новый файл и файлы приложений.
//  6. Архивируем старые версии (< nextVer) в папку "Архив\vN".
//  7. Пишем запись о новой версии в БД.
func (s *DocumentService) UploadVersion(
	ctx context.Context,
	contractID string,
	docID int64,
	origFilename string,
	fileReader io.Reader,
	formType string,
	comment string,
	copyAttachments bool,
	userID *int64,
) (int, error) {
	c, err := s.contractRepo.GetByID(ctx, contractID)
	if err != nil {
		return 0, err
	}
	if c.ProjectURL == "" {
		return 0, ErrDocProjectURLRequired
	}

	doc, err := s.repo.GetDocumentFull(ctx, docID)
	if err != nil {
		return 0, err
	}

	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(origFilename), "."))
	if ext != "pdf" && ext != "doc" && ext != "docx" {
		return 0, ErrDocInvalidExt
	}

	if formType == "" {
		formType = "draft"
	}

	// Номер новой версии (MAX(version_num) + 1).
	nextVer, err := s.repo.NextVersionNumber(ctx, doc.ID)
	if err != nil {
		return 0, err
	}

	// Путь для файла новой версии:
	// - рабочий этап: <этап>\vN ... <form>.ext
	// - подписан:     корень папки документа, ... signed.ext
	relPath := BuildDocRelPath(c, doc, doc.CurrentStage, formType, ext, nextVer)

	fullPath, err := SaveFileToUNC(c.ProjectURL, relPath, fileReader)
	if err != nil {
		return 0, err
	}

	// 1. СНАЧАЛА обрабатываем приложения новой версии, пока старая папка ещё на месте.
	attRelPath := BuildAttachmentsRelPath(doc, doc.CurrentStage, nextVer)
	if copyAttachments {
		prevAttRelPath := ""
		if len(doc.Versions) > 0 {
			prevAttRelPath = doc.Versions[0].AttachmentsRelPath
		}
		_ = CopyDirContentsOnUNC(c.ProjectURL, prevAttRelPath, attRelPath)
	} else {
		if doc.CurrentStage == "signed" {
			// Вариант C: старую папку подписанных приложений уводим в Архив\vPrev\Приложения,
			// а для новой версии создаём пустую "Приложения подписаны".
			prevVerNum := 0
			if len(doc.Versions) > 0 {
				prevVerNum = doc.Versions[0].VersionNum
			}
			if prevVerNum > 0 && attRelPath != "" {
				archiveAtt := filepath.Join("2) Договор", getDocBaseFolder(doc), "Архив", fmt.Sprintf("v%d", prevVerNum), "Приложения")
				_ = MoveDirOnUNC(c.ProjectURL, attRelPath, archiveAtt)
			}
		}
		// Создаём пустую папку приложений для новой версии.
		_ = os.MkdirAll(filepath.Join(c.ProjectURL, attRelPath), 0755)
	}

	// Если документ подписан — новая версия тоже подписанная:
	// вешаем Read-Only на файл и на приложения.
	if doc.CurrentStage == "signed" {
		_ = os.Chmod(fullPath, 0444)
		if attRelPath != "" {
			attFullDir := filepath.Join(c.ProjectURL, attRelPath)
			if entries, err := os.ReadDir(attFullDir); err == nil {
				for _, e := range entries {
					if !e.IsDir() {
						_ = os.Chmod(filepath.Join(attFullDir, e.Name()), 0444)
					}
				}
			}
		}
	}

	// 2. ТЕПЕРЬ архивируем старые версии (< nextVer) в "Архив\vN".
	s.ArchiveOldVersionsBefore(ctx, c, doc, nextVer)

	ver := &models.DocumentVersion{
		DocumentID:         doc.ID,
		VersionNum:         nextVer,
		RelPath:            relPath,
		AttachmentsRelPath: attRelPath,
		FileName:           filepath.Base(relPath),
		FileExt:            ext,
		FormType:           formType,
		Comment:            strings.TrimSpace(comment),
		UploadedBy:         userID,
	}

	if err := s.repo.AddVersion(ctx, ver); err != nil {
		_ = os.Remove(fullPath)
		return 0, err
	}

	return nextVer, nil
}

// GenerateFromTemplate формирует новую версию .docx из шаблона Word.
// Поведение с приложениями — как в UploadVersion:
//   - чекбокс установлен: копируем приложения из предыдущей версии;
//   - чекбокс снят и документ подписан: старую "Приложения подписаны" переносим
//     в Архив\vPrev\Приложения, создаём пустую "Приложения подписаны";
//   - если документ подписан: вешаем Read-Only (0444) на новый файл и приложения.
func (s *DocumentService) GenerateFromTemplate(
	ctx context.Context,
	contractID string,
	docID int64,
	templateName string,
	copyAttachments bool,
	userID *int64,
) (int, error) {
	templateName = filepath.Base(strings.TrimSpace(templateName))
	if templateName == "" || templateName == "." {
		return 0, ErrDocTemplateRequired
	}

	c, err := s.contractRepo.GetByID(ctx, contractID)
	if err != nil {
		return 0, err
	}
	if c.ProjectURL == "" {
		return 0, ErrDocProjectURLRequired
	}

	doc, err := s.repo.GetDocumentFull(ctx, docID)
	if err != nil {
		return 0, err
	}

	// Название контрагента для подстановки {{COUNTERPARTY_NAME}}.
	cpName := ""
	if c.CounterpartyID != "" && s.cpRepo != nil {
		if cp, err := s.cpRepo.GetByID(ctx, c.CounterpartyID); err == nil && cp != nil {
			cpName = cp.Name
		}
	}

	contractDate := ""
	if c.ContractDate != nil {
		contractDate = c.ContractDate.Format("02.01.2006")
	}

	docDateStr := ""
	if doc.DocDate != nil {
		docDateStr = doc.DocDate.Format("02.01.2006")
	}

	replacements := map[string]string{
		"{{CONTRACT_ID}}":       c.ID,
		"{{CONTRACT_NUMBER}}":   c.ContractNumber,
		"{{CONTRACT_DATE}}":     contractDate,
		"{{WORK_NAME}}":         c.WorkName,
		"{{SHORT_NAME}}":        c.ShortName,
		"{{COUNTERPARTY_NAME}}": cpName,
		"{{DOC_NUMBER}}":        doc.Number,
		"{{DOC_TITLE}}":         doc.Title,
		"{{TODAY}}":             time.Now().Format("02.01.2006"),
		"{{DOC_DATE}}":          docDateStr,
	}

	// Номер новой версии.
	nextVer, err := s.repo.NextVersionNumber(ctx, doc.ID)
	if err != nil {
		return 0, err
	}

	// Путь для нового .docx.
	relPath := BuildDocRelPath(c, doc, doc.CurrentStage, "draft", "docx", nextVer)

	destFullPath := filepath.Join(c.ProjectURL, relPath)
	templateFullPath := filepath.Join(s.templatesDir(), templateName)

	// Генерируем .docx по шаблону с подстановками.
	if err := GenerateDocxFromTemplate(templateFullPath, destFullPath, replacements); err != nil {
		return 0, err
	}

	// 1. СНАЧАЛА обрабатываем приложения, пока старая папка на месте.
	attRelPath := BuildAttachmentsRelPath(doc, doc.CurrentStage, nextVer)
	if copyAttachments {
		prevAttRelPath := ""
		if len(doc.Versions) > 0 {
			prevAttRelPath = doc.Versions[0].AttachmentsRelPath
		}
		_ = CopyDirContentsOnUNC(c.ProjectURL, prevAttRelPath, attRelPath)
	} else {
		if doc.CurrentStage == "signed" {
			prevVerNum := 0
			if len(doc.Versions) > 0 {
				prevVerNum = doc.Versions[0].VersionNum
			}
			if prevVerNum > 0 && attRelPath != "" {
				archiveAtt := filepath.Join("2) Договор", getDocBaseFolder(doc), "Архив", fmt.Sprintf("v%d", prevVerNum), "Приложения")
				_ = MoveDirOnUNC(c.ProjectURL, attRelPath, archiveAtt)
			}
		}
		_ = os.MkdirAll(filepath.Join(c.ProjectURL, attRelPath), 0755)
	}

	// Если документ подписан — новая версия тоже подписанная:
	// вешаем Read-Only на файл и на приложения.
	if doc.CurrentStage == "signed" {
		_ = os.Chmod(destFullPath, 0444)
		if attRelPath != "" {
			attFullDir := filepath.Join(c.ProjectURL, attRelPath)
			if entries, err := os.ReadDir(attFullDir); err == nil {
				for _, e := range entries {
					if !e.IsDir() {
						_ = os.Chmod(filepath.Join(attFullDir, e.Name()), 0444)
					}
				}
			}
		}
	}

	// 2. ТЕПЕРЬ архивируем старые версии (< nextVer) в "Архив\vN".
	s.ArchiveOldVersionsBefore(ctx, c, doc, nextVer)

	ver := &models.DocumentVersion{
		DocumentID:         doc.ID,
		VersionNum:         nextVer,
		RelPath:            relPath,
		AttachmentsRelPath: attRelPath,
		FileName:           filepath.Base(relPath),
		FileExt:            "docx",
		FormType:           "draft",
		Comment:            "Из шаблона: " + templateName,
		UploadedBy:         userID,
	}

	if err := s.repo.AddVersion(ctx, ver); err != nil {
		_ = os.Remove(destFullPath)
		return 0, err
	}

	return nextVer, nil
}

// DeleteVersion удаляет промежуточную версию из БД (крайнюю удалять запрещено).
func (s *DocumentService) DeleteVersion(ctx context.Context, docID, verID int64) error {
	doc, err := s.repo.GetDocumentFull(ctx, docID)
	if err != nil {
		return err
	}
	if len(doc.Versions) > 0 && doc.Versions[0].ID == verID {
		return fmt.Errorf("нельзя удалить актуальную (крайнюю) версию документа")
	}
	return s.repo.DeleteVersion(ctx, verID)
}

// GetDocumentFull возвращает документ с версиями, историей и списком файлов из папок приложений.
func (s *DocumentService) GetDocumentFull(ctx context.Context, contractID string, docID int64) (*models.ContractDocument, error) {
	doc, err := s.repo.GetDocumentFull(ctx, docID)
	if err != nil {
		return nil, err
	}
	if c, err := s.contractRepo.GetByID(ctx, contractID); err == nil && c.ProjectURL != "" {
		for i := range doc.Versions {
			doc.Versions[i].AttachmentFiles = ListDirFilesOnUNC(c.ProjectURL, doc.Versions[i].AttachmentsRelPath)
		}
	}
	return doc, nil
}

// AddHistory записывает событие согласования/отправки и выполняет файловые операции.
//
// Логика работы с файлами:
//   - рабочий этап: переносим файл версии и приложения в папку нового этапа,
//     старую папку этапа и старую папку приложений удаляем, если опустели;
//   - signed: копируем подписанный файл в корень, приложения — в
//     "Приложения подписаны", вешаем Read-Only (0444) на корневой файл и на
//     файлы подписанных приложений, затем старые версии (< текущей) уходят в "Архив\vN",
//     а исходные файлы/папки этапа удаляются, если опустели.
//
// Повторное подписание запрещено: если документ уже в статусе "signed" и снова
// приходит stage=signed — возвращаем ошибку (файловые операции не выполняем).
func (s *DocumentService) AddHistory(ctx context.Context, contractID string, h *models.DocumentHistory) error {
	h.Stage = strings.TrimSpace(h.Stage)
	h.FormType = strings.TrimSpace(h.FormType)
	h.RecipientInfo = strings.TrimSpace(h.RecipientInfo)
	h.Note = strings.TrimSpace(h.Note)

	if h.Stage == "" {
		h.Stage = "draft"
	}
	if h.FormType == "" {
		h.FormType = "draft"
	}

	if h.Stage == "signed" {
		h.RecipientInfo = ""
	}

	// Читаем ТЕКУЩИЙ документ ДО записи истории, чтобы проверить повторное подписание.
	// (repo.AddHistory обновляет current_stage, поэтому проверять надо до вызова.)
	docBefore, errBefore := s.repo.GetDocumentByID(ctx, h.DocumentID)
	if errBefore == nil && docBefore != nil && h.Stage == "signed" && docBefore.CurrentStage == "signed" {
		log.Printf("AddHistory: skip repeated signed for doc %d", docBefore.ID)
		return fmt.Errorf("документ уже подписан")
	}

	if err := s.repo.AddHistory(ctx, h); err != nil {
		return err
	}

	if h.VersionID == nil || *h.VersionID <= 0 {
		return nil
	}

	c, errC := s.contractRepo.GetByID(ctx, contractID)
	doc, errD := s.repo.GetDocumentByID(ctx, h.DocumentID)
	ver, errV := s.repo.GetVersionByID(ctx, *h.VersionID)

	if errC != nil || errD != nil || errV != nil || c.ProjectURL == "" {
		log.Printf("AddHistory: skip fs ops (errC=%v errD=%v errV=%v projectURL=%q)", errC, errD, errV, c.ProjectURL)
		return nil
	}

	if h.Stage == "signed" {
		signedRel := BuildDocRelPath(c, doc, "signed", h.FormType, ver.FileExt, ver.VersionNum)
		signedAtt := BuildAttachmentsRelPath(doc, "signed", ver.VersionNum)

		// 1. Копия подписанного файла в корень документа.
		if err := CopyFileOnUNC(c.ProjectURL, ver.RelPath, signedRel); err != nil {
			log.Printf("signed: copy file %s -> %s: %v", ver.RelPath, signedRel, err)
		}

		// 2. Копия приложений в "Приложения подписаны".
		if err := CopyDirContentsOnUNC(c.ProjectURL, ver.AttachmentsRelPath, signedAtt); err != nil {
			log.Printf("signed: copy attachments %s -> %s: %v", ver.AttachmentsRelPath, signedAtt, err)
		}

		// 3. Вешаем Read-Only на корневой подписанный файл.
		signedFull := filepath.Join(c.ProjectURL, signedRel)
		if err := os.Chmod(signedFull, 0444); err != nil {
			log.Printf("signed: chmod 0444 %s: %v", signedRel, err)
		}

		// 4. Вешаем Read-Only на файлы в папке "Приложения подписаны" (если она есть).
		if signedAtt != "" {
			attFullDir := filepath.Join(c.ProjectURL, signedAtt)
			if entries, err := os.ReadDir(attFullDir); err == nil {
				for _, e := range entries {
					if !e.IsDir() {
						_ = os.Chmod(filepath.Join(attFullDir, e.Name()), 0444)
					}
				}
			}
		}

		// 5. Удаляем исходный файл из рабочей папки этапа (он теперь в корне).
		oldFileFull := filepath.Join(c.ProjectURL, ver.RelPath)
		_ = os.Chmod(oldFileFull, 0666)
		if err := os.Remove(oldFileFull); err != nil {
			log.Printf("signed: remove old file %s: %v", ver.RelPath, err)
		}

		// 6. Удаляем исходную папку приложений из рабочей папки этапа.
		if ver.AttachmentsRelPath != "" && ver.AttachmentsRelPath != signedAtt {
			RemoveDirOnUNC(c.ProjectURL, ver.AttachmentsRelPath)
		}

		// 7. Чистим опустевшие папки этапа.
		RemoveDirIfEmpty(c.ProjectURL, filepath.Dir(ver.RelPath))

		// 8. Обновляем путь версии в БД на корневой signed.
		if err := s.repo.UpdateVersionPath(ctx, ver.ID, signedRel, filepath.Base(signedRel), signedAtt); err != nil {
			log.Printf("signed: update version path %d: %v", ver.ID, err)
		}

		// 9. Остальные старые версии (< текущей) — в Архив.
		s.ArchiveOldVersionsBefore(ctx, c, doc, ver.VersionNum)
		return nil
	}

	// Рабочие этапы: переносим файл и приложения в папку нового этапа.
	newRelPath := BuildDocRelPath(c, doc, h.Stage, h.FormType, ver.FileExt, ver.VersionNum)
	newAttRelPath := BuildAttachmentsRelPath(doc, h.Stage, ver.VersionNum)

	if ver.RelPath != newRelPath {
		if err := MoveFileOnUNC(c.ProjectURL, ver.RelPath, newRelPath); err != nil {
			log.Printf("stage %s: move file %s -> %s: %v", h.Stage, ver.RelPath, newRelPath, err)
		}
	}

	if ver.AttachmentsRelPath != "" && ver.AttachmentsRelPath != newAttRelPath {
		if err := CopyDirContentsOnUNC(c.ProjectURL, ver.AttachmentsRelPath, newAttRelPath); err != nil {
			log.Printf("stage %s: copy attachments %s -> %s: %v", h.Stage, ver.AttachmentsRelPath, newAttRelPath, err)
		}
		RemoveDirOnUNC(c.ProjectURL, ver.AttachmentsRelPath)
	}

	// Чистим опустевшую папку этапа, но НЕ саму папку документа
	// (при отзыве подписания файл переносится из корня документа — нельзя удалить корень).
	if ver.RelPath != newRelPath {
		oldDir := filepath.Dir(ver.RelPath)
		if filepath.Base(oldDir) != getDocBaseFolder(doc) {
			RemoveDirIfEmpty(c.ProjectURL, oldDir)
		}
	}

	if err := s.repo.UpdateVersionPath(ctx, ver.ID, newRelPath, filepath.Base(newRelPath), newAttRelPath); err != nil {
		log.Printf("stage %s: update version path %d: %v", h.Stage, ver.ID, err)
	}

	return nil
}

// UploadAttachments загружает один или несколько файлов любого расширения в папку приложений версии.
func (s *DocumentService) UploadAttachments(
	ctx context.Context,
	contractID string,
	verID int64,
	files []*multipart.FileHeader,
) error {
	c, err := s.contractRepo.GetByID(ctx, contractID)
	if err != nil {
		return err
	}
	if c.ProjectURL == "" {
		return ErrDocProjectURLRequired
	}

	ver, err := s.repo.GetVersionByID(ctx, verID)
	if err != nil {
		return err
	}
	if ver.AttachmentsRelPath == "" {
		return fmt.Errorf("у версии не задана папка приложений")
	}

	targetDir := filepath.Join(c.ProjectURL, ver.AttachmentsRelPath)
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return fmt.Errorf("не удалось создать папку приложений: %w", err)
	}

	for _, fh := range files {
		src, err := fh.Open()
		if err != nil {
			continue
		}
		cleanName := sanitizeFilename(filepath.Base(fh.Filename))
		if cleanName == "" {
			src.Close()
			continue
		}
		destPath := filepath.Join(targetDir, cleanName)
		_ = os.Chmod(destPath, 0666)

		dst, err := os.Create(destPath)
		if err == nil {
			_, _ = io.Copy(dst, src)
			dst.Close()
		}
		src.Close()
	}

	return nil
}

func (s *DocumentService) DeleteDocument(ctx context.Context, docID int64) error {
	return s.repo.DeleteDocument(ctx, docID)
}

func (s *DocumentService) ListDocxTemplates() []string {
	dir := s.templatesDir()
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var res []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".docx") && !strings.HasPrefix(e.Name(), "~$") {
			res = append(res, e.Name())
		}
	}
	return res
}

func (s *DocumentService) GetDocumentByID(ctx context.Context, docID int64) (*models.ContractDocument, error) {
	return s.repo.GetDocumentByID(ctx, docID)
}

func (s *DocumentService) UpdateDocument(ctx context.Context, d *models.ContractDocument) error {
	d.Title = strings.TrimSpace(d.Title)
	d.Number = strings.TrimSpace(d.Number)
	d.HolderInfo = strings.TrimSpace(d.HolderInfo)

	if d.Title == "" {
		return ErrDocTitleRequired
	}
	if d.DocType == "" {
		d.DocType = "main"
	}

	// Подтягиваем актуальный CurrentStage документа (в форме его нет)
	if existing, err := s.repo.GetDocumentByID(ctx, d.ID); err == nil && existing != nil {
		d.CurrentStage = existing.CurrentStage
	}

	if err := s.repo.UpdateDocument(ctx, d); err != nil {
		return err
	}

	c, err := s.contractRepo.GetByID(ctx, d.ContractID)
	if err != nil {
		return nil
	}

	// Для основного договора синхронизируем номер/дату в карточке договора
	if d.DocType == "main" {
		if err := s.contractRepo.UpdateNumberDate(ctx, c.ID, d.Number, d.DocDate); err != nil {
			log.Printf("update contract number/date %s: %v", c.ID, err)
		} else {
			c.ContractNumber = d.Number
			c.ContractDate = d.DocDate
		}
	}

	s.RenameDocumentFiles(ctx, c, d)
	return nil
}

// StageFolderName переводит код этапа в понятное имя подпапки на сервере.
func StageFolderName(stage string) string {
	switch stage {
	case "signed":
		return ""
	case "draft":
		return "Подготовка проекта"
	case "internal_review":
		return "Внутреннее согласование"
	case "client_review":
		return "На рассмотрении у контрагента"
	case "rework":
		return "На доработке"
	case "signing":
		return "На подписании"
	default:
		return "В работе"
	}
}

// BuildAttachmentsRelPath формирует относительный путь к папке приложений конкретной версии.
func BuildAttachmentsRelPath(doc *models.ContractDocument, stage string, versionNum int) string {
	docFolder := getDocBaseFolder(doc)
	if stage == "signed" {
		return filepath.Join("2) Договор", docFolder, "Приложения подписаны")
	}
	attFolder := fmt.Sprintf("v%d Приложения", versionNum)
	return filepath.Join("2) Договор", docFolder, StageFolderName(stage), attFolder)
}

func getDocBaseFolder(doc *models.ContractDocument) string {
	if doc.DocType == "addendum" {
		if cleanNum := sanitizeFilename(doc.Number); cleanNum != "" {
			return "ДС " + cleanNum
		}
		return "Доп соглашения"
	}
	return "Основной договор"
}

// CopyFileOnUNC создаёт копию файла на сервере (исходный файл остаётся на месте) и вешает Read-Only.
func CopyFileOnUNC(projectURL, oldRelPath, newRelPath string) error {
	oldFull := filepath.Join(projectURL, oldRelPath)
	if oldFull == filepath.Join(projectURL, newRelPath) {
		return nil
	}
	f, err := os.Open(oldFull)
	if err != nil {
		return fmt.Errorf("не удалось открыть исходный файл для копирования: %w", err)
	}
	defer f.Close()

	_, err = SaveFileToUNC(projectURL, newRelPath, f)
	return err
}

// CopyDirContentsOnUNC копирует все файлы из старой папки приложений в новую (если старая существует).
func CopyDirContentsOnUNC(projectURL, oldAttRelPath, newAttRelPath string) error {
	if projectURL == "" || newAttRelPath == "" {
		return nil
	}
	newFullDir := filepath.Join(projectURL, newAttRelPath)
	if err := os.MkdirAll(newFullDir, 0755); err != nil {
		return err
	}

	if oldAttRelPath == "" || oldAttRelPath == newAttRelPath {
		return nil
	}

	oldFullDir := filepath.Join(projectURL, oldAttRelPath)
	entries, err := os.ReadDir(oldFullDir)
	if err != nil {
		log.Printf("CopyDirContentsOnUNC: read %s: %v", oldFullDir, err)
		return nil
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		srcPath := filepath.Join(oldFullDir, entry.Name())
		dstPath := filepath.Join(newFullDir, entry.Name())

		if _, err := os.Stat(dstPath); err == nil {
			continue
		}

		in, err := os.Open(srcPath)
		if err != nil {
			continue
		}
		out, err := os.Create(dstPath)
		if err != nil {
			in.Close()
			continue
		}
		_, _ = io.Copy(out, in)
		in.Close()
		out.Close()
	}
	return nil
}

// ListDirFilesOnUNC возвращает имена всех файлов внутри папки приложений на сервере.
func ListDirFilesOnUNC(projectURL, attRelPath string) []string {
	if projectURL == "" || attRelPath == "" {
		return nil
	}
	fullDir := filepath.Join(projectURL, attRelPath)
	entries, err := os.ReadDir(fullDir)
	if err != nil {
		return nil
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && !strings.HasPrefix(e.Name(), "~$") && e.Name() != "Thumbs.db" {
			files = append(files, e.Name())
		}
	}
	return files
}

// TemplatesDir возвращает путь к папке с шаблонами договоров (.docx).
func (s *DocumentService) TemplatesDir() string {
	if s.templatesDir == nil {
		return ""
	}
	return s.templatesDir()
}

// RemoveDirIfEmpty удаляет директорию, если в ней нет файлов (рекурсивно поднимается вверх,
// но не выше projectURL и не выше папки "2) Договор").
func RemoveDirIfEmpty(projectURL, relDir string) {
	if projectURL == "" || relDir == "" {
		return
	}
	relDir = filepath.Clean(relDir)
	if relDir == "." || relDir == "" || strings.HasPrefix(relDir, "..") {
		return
	}

	full := filepath.Join(projectURL, relDir)
	entries, err := os.ReadDir(full)
	if err != nil || len(entries) > 0 {
		return
	}
	if err := os.Remove(full); err != nil {
		return
	}

	parent := filepath.Dir(relDir)
	if parent == "." || parent == relDir {
		return
	}
	base := filepath.Base(parent)
	if base == "2) Договор" || parent == "2) Договор" {
		return
	}
	RemoveDirIfEmpty(projectURL, parent)
}

// RemoveDirOnUNC удаляет все файлы в папке и саму папку.
func RemoveDirOnUNC(projectURL, relDir string) {
	if projectURL == "" || relDir == "" {
		return
	}
	full := filepath.Join(projectURL, relDir)
	entries, err := os.ReadDir(full)
	if err != nil {
		return
	}
	for _, e := range entries {
		p := filepath.Join(full, e.Name())
		if e.IsDir() {
			RemoveDirOnUNC(projectURL, filepath.Join(relDir, e.Name()))
		} else {
			_ = os.Chmod(p, 0666)
			_ = os.Remove(p)
		}
	}
	_ = os.Remove(full)
	RemoveDirIfEmpty(projectURL, filepath.Dir(relDir))
}

// ArchiveOldVersionsBefore переносит в "Архив\vN" все версии документа с номером < beforeVer.
// Старые папки этапов/приложений удаляются, если опустели.
//
// Исключение: если папка приложений старой версии совпадает с папкой приложений
// новой (сохраняемой) подписанной версии (для stage == "signed" это
// "Приложения подписаны"), то саму папку в корне НЕ трогаем, а в Архив\vN\Приложения
// кладём её КОПИЮ.
//
// Для архивных версий, которые были подписаны (их файл лежал в корне — путь без
// папки этапа), на файл в Архиве и на файлы приложений вешаем Read-Only (0444),
// т.к. это исторический документ.
func (s *DocumentService) ArchiveOldVersionsBefore(ctx context.Context, c *models.Contract, doc *models.ContractDocument, beforeVer int) {
	if c == nil || doc == nil || c.ProjectURL == "" {
		return
	}
	fullDoc, err := s.repo.GetDocumentFull(ctx, doc.ID)
	if err != nil {
		log.Printf("archive-old: get doc %d: %v", doc.ID, err)
		return
	}

	docFolder := getDocBaseFolder(fullDoc)
	archiveBase := filepath.Join("2) Договор", docFolder, "Архив")

	// Папка приложений новой (сохраняемой) версии — её не переносим,
	// если она совпадает с папкой приложений старой версии.
	var keepAttRel string
	if doc.CurrentStage == "signed" {
		keepAttRel = BuildAttachmentsRelPath(doc, "signed", beforeVer)
	}

	needArchive := false
	for _, v := range fullDoc.Versions {
		if v.VersionNum < beforeVer && !strings.Contains(v.RelPath, "Архив") {
			needArchive = true
			break
		}
	}
	if !needArchive {
		return
	}

	if err := os.MkdirAll(filepath.Join(c.ProjectURL, archiveBase), 0755); err != nil {
		log.Printf("archive-old: mkdir %s: %v", archiveBase, err)
		return
	}

	for _, v := range fullDoc.Versions {
		if v.VersionNum >= beforeVer {
			continue
		}
		if strings.Contains(v.RelPath, "Архив") {
			continue
		}

		verDir := filepath.Join(archiveBase, fmt.Sprintf("v%d", v.VersionNum))
		newVerRel := filepath.Join(verDir, filepath.Base(v.RelPath))
		newAttRel := filepath.Join(verDir, "Приложения")

		// Признак подписанной версии: файл лежит в корне папки документа
		// (путь "2) Договор\<docFolder>\<файл>", без промежуточной папки этапа).
		isSignedPath := strings.Count(filepath.ToSlash(v.RelPath), "/") == 2

		// 1. Файл версии — переносим в Архив всегда.
		if err := MoveFileOnUNC(c.ProjectURL, v.RelPath, newVerRel); err != nil {
			log.Printf("archive-old: move file v%d %s -> %s: %v", v.VersionNum, v.RelPath, newVerRel, err)
		}

		// Если это подписанный исторический файл — вешаем Read-Only на файл в Архиве.
		if isSignedPath {
			_ = os.Chmod(filepath.Join(c.ProjectURL, newVerRel), 0444)
		}

		// 2. Папка приложений.
		if v.AttachmentsRelPath != "" {
			if v.AttachmentsRelPath == keepAttRel {
				// Папка остаётся в корне — копируем её содержимое в Архив\vN\Приложения.
				_ = CopyDirContentsOnUNC(c.ProjectURL, v.AttachmentsRelPath, newAttRel)
			} else if _, statErr := os.Stat(filepath.Join(c.ProjectURL, v.AttachmentsRelPath)); statErr == nil {
				if err := MoveDirOnUNC(c.ProjectURL, v.AttachmentsRelPath, newAttRel); err != nil {
					log.Printf("archive-old: move dir v%d %s -> %s: %v", v.VersionNum, v.AttachmentsRelPath, newAttRel, err)
				}
			}

			// Для подписанной исторической версии — Read-Only на файлы приложений в Архиве.
			if isSignedPath {
				archAttFull := filepath.Join(c.ProjectURL, newAttRel)
				if entries, err := os.ReadDir(archAttFull); err == nil {
					for _, e := range entries {
						if !e.IsDir() {
							_ = os.Chmod(filepath.Join(archAttFull, e.Name()), 0444)
						}
					}
				}
			}
		}

		// 3. Чистим опустевшие папки этапа/приложений.
		oldStageDir := filepath.Dir(v.RelPath)
		oldAttDir := ""
		if v.AttachmentsRelPath != "" {
			oldAttDir = filepath.Dir(v.AttachmentsRelPath)
		}
		RemoveDirIfEmpty(c.ProjectURL, oldStageDir)
		if oldAttDir != "" {
			RemoveDirIfEmpty(c.ProjectURL, oldAttDir)
		}

		// 4. Обновляем путь в БД.
		if err := s.repo.UpdateVersionPath(ctx, v.ID, newVerRel, filepath.Base(newVerRel), newAttRel); err != nil {
			log.Printf("archive-old: update version path %d: %v", v.ID, err)
		}
	}
}

// RenameDocumentFiles переименовывает документ после изменения реквизитов:
//  1. Переименовывает корневую папку документа (например, "ДС_1" → "ДС_2"),
//     перенося всё её содержимое (файлы версий, папки приложений, "Архив").
//  2. Обновляет пути ВСЕХ версий в БД (включая архивные) — заменяет префикс папки.
//  3. Переименовывает файлы неархивных версий в соответствии с новыми номером/датой,
//     НЕ меняя папку этапа (файл остаётся в той же подпапке).
//
// Архивные версии (путь содержит "Архив") на шаге 3 не трогаем — только шаг 2
// (если переименовалась сама папка документа).
func (s *DocumentService) RenameDocumentFiles(ctx context.Context, c *models.Contract, doc *models.ContractDocument) {
	if c == nil || doc == nil || c.ProjectURL == "" {
		return
	}

	fullDoc, err := s.repo.GetDocumentFull(ctx, doc.ID)
	if err != nil {
		log.Printf("rename: get doc %d: %v", doc.ID, err)
		return
	}

	// ---------- Шаг 1. Переименование папки документа ----------
	oldFolder := getDocBaseFolderFromPath(fullDoc)
	newFolder := getDocBaseFolder(doc)

	if oldFolder != "" && newFolder != "" && oldFolder != newFolder {
		oldRel := filepath.Join("2) Договор", oldFolder)
		newRel := filepath.Join("2) Договор", newFolder)

		oldFull := filepath.Join(c.ProjectURL, oldRel)
		if _, statErr := os.Stat(oldFull); statErr == nil {
			if err := MoveDirOnUNC(c.ProjectURL, oldRel, newRel); err != nil {
				log.Printf("rename: move doc folder %s -> %s: %v", oldRel, newRel, err)
				return
			}
			log.Printf("rename: doc folder %s -> %s", oldRel, newRel)

			// ---------- Шаг 2. Обновляем пути всех версий (включая архивные) ----------
			// После переноса папки все версии лежат по новым путям.
			// Проходим по всем версиям и заменяем префикс папки в RelPath / AttachmentsRelPath.
			fullDoc, err = s.repo.GetDocumentFull(ctx, doc.ID)
			if err != nil {
				log.Printf("rename: reload doc %d: %v", doc.ID, err)
				return
			}
			for _, v := range fullDoc.Versions {
				newVerRel := replaceFolderPrefix(v.RelPath, oldFolder, newFolder)
				newAttRel := replaceFolderPrefix(v.AttachmentsRelPath, oldFolder, newFolder)
				if newVerRel != v.RelPath || newAttRel != v.AttachmentsRelPath {
					if err := s.repo.UpdateVersionPath(ctx, v.ID, newVerRel, filepath.Base(newVerRel), newAttRel); err != nil {
						log.Printf("rename: update path after folder rename v%d: %v", v.VersionNum, err)
					}
				}
			}

			// Перечитываем ещё раз, чтобы шаг 3 работал с актуальными путями.
			fullDoc, err = s.repo.GetDocumentFull(ctx, doc.ID)
			if err != nil {
				log.Printf("rename: reload doc %d (step3): %v", doc.ID, err)
				return
			}
		}
	}

	// ---------- Шаг 3. Переименование файлов неархивных версий ----------
	// Этап для формирования имени: если в переданном doc.CurrentStage пусто —
	// берём из полного документа (например, при редактировании карточки этап не передаётся).
	stageForName := doc.CurrentStage
	if stageForName == "" {
		stageForName = fullDoc.CurrentStage
	}

	for _, v := range fullDoc.Versions {
		// Архивные версии не переименовываем — они исторические.
		if strings.Contains(v.RelPath, "Архив") {
			continue
		}

		// Строим «эталонный» путь через BuildDocRelPath — из него берём только имя файла.
		built := BuildDocRelPath(c, doc, stageForName, v.FormType, v.FileExt, v.VersionNum)
		newFileName := filepath.Base(built)

		// Папку оставляем ту же, где файл лежит сейчас (после шага 1 это уже новая папка документа).
		newRel := filepath.Join(filepath.Dir(v.RelPath), newFileName)

		// Имя не изменилось — пропускаем.
		if newRel == v.RelPath {
			continue
		}

		// Переименовываем на диске.
		if err := MoveFileOnUNC(c.ProjectURL, v.RelPath, newRel); err != nil {
			log.Printf("rename: move v%d %s -> %s: %v", v.VersionNum, v.RelPath, newRel, err)
			continue
		}

		// Обновляем путь и имя файла в БД; папку приложений не меняем.
		if err := s.repo.UpdateVersionPath(ctx, v.ID, newRel, filepath.Base(newRel), v.AttachmentsRelPath); err != nil {
			log.Printf("rename: update version path %d: %v", v.ID, err)
		}
	}
}

// getDocBaseFolderFromPath определяет текущее имя папки документа по пути первой версии.
// Формат пути: "2) Договор\<docFolder>\<этап>\<файл>" или "2) Договор\<docFolder>\<файл>" (signed).
// Возвращает "" если версий нет или путь нестандартный.
func getDocBaseFolderFromPath(doc *models.ContractDocument) string {
	if doc == nil {
		return ""
	}
	for _, v := range doc.Versions {
		rel := filepath.ToSlash(v.RelPath)
		parts := strings.Split(rel, "/")
		if len(parts) >= 2 && parts[0] == "2) Договор" {
			return parts[1]
		}
	}
	return ""
}

// replaceFolderPrefix заменяет префикс папки документа в относительном пути:
// "2) Договор\ДС_1\..." → "2) Договор\ДС_2\...".
// Если путь не начинается с ожидаемого префикса — возвращает его без изменений.
func replaceFolderPrefix(rel, oldFolder, newFolder string) string {
	if rel == "" {
		return rel
	}
	oldPrefix := filepath.Join("2) Договор", oldFolder)
	newPrefix := filepath.Join("2) Договор", newFolder)

	// Нормализуем разделители для сравнения (на Windows filepath.Join даёт '\',
	// но в БД пути могут храниться с '\' или '/', в зависимости от ОС, где создавались).
	relNorm := filepath.Clean(rel)
	oldPrefixNorm := filepath.Clean(oldPrefix)

	if relNorm == oldPrefixNorm {
		return newPrefix
	}
	if strings.HasPrefix(relNorm, oldPrefixNorm+string(filepath.Separator)) {
		return newPrefix + relNorm[len(oldPrefixNorm):]
	}
	// Иногда пути в БД могут быть с '/' — пробуем и такой вариант.
	oldPrefixSlash := filepath.ToSlash(oldPrefix)
	relSlash := filepath.ToSlash(rel)
	if strings.HasPrefix(relSlash, oldPrefixSlash+"/") {
		tail := strings.TrimPrefix(relSlash, oldPrefixSlash)
		return filepath.ToSlash(newPrefix) + tail
	}
	return rel
}

// GetRecentDocumentEvents возвращает последние N событий из истории документов.
func (s *DocumentService) GetRecentDocumentEvents(ctx context.Context, limit int) ([]db.RecentDocumentEvent, error) {
	return s.repo.ListRecentEvents(ctx, limit)
}

// GetAttentionDocuments возвращает документы, требующие внимания юриста.
func (s *DocumentService) GetAttentionDocuments(ctx context.Context, limit int) ([]db.AttentionDocument, error) {
	return s.repo.ListAttentionDocuments(ctx, limit)
}

// GetContractsSummary возвращает сводку по документам для юриста.
func (s *DocumentService) GetContractsSummary(ctx context.Context) (*db.DocumentsSummary, error) {
	return s.repo.ContractsSummary(ctx)
}

// GetLatestDocumentEvents возвращает по одному последнему событию на документ.
func (s *DocumentService) GetLatestDocumentEvents(ctx context.Context, limit int) ([]db.RecentDocumentEvent, error) {
	return s.repo.ListLatestEventsPerDocument(ctx, limit)
}
