package main

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	// Агент — только обработчик протокола pm-agent://.
	// Запускается браузером при клике по ссылке, ничего не держит в фоне.
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "pm-agent://") {
		handleProtocolURL(os.Args[1])
	}
}

func handleProtocolURL(raw string) {
	// 1. Убираем протокол
	cleanURL := strings.TrimPrefix(raw, "pm-agent://")

	// 2. Убираем слэши в начале и в конце
	cleanURL = strings.Trim(cleanURL, "/")

	// 3. Обрабатываем команду open (поддерживаем и open?, и open/?)
	if strings.HasPrefix(cleanURL, "open?") || strings.HasPrefix(cleanURL, "open/?") {
		idx := strings.Index(cleanURL, "path=")
		if idx != -1 {
			path := cleanURL[idx+5:]
			if unescaped, err := url.QueryUnescape(path); err == nil {
				path = unescaped
			}
			if path != "" {
				_ = exec.Command("explorer", path).Start()
			}
		}
	} else if strings.HasPrefix(cleanURL, "pick-file") {
		var initialPath string
		var filterType string

		if idx := strings.Index(cleanURL, "path="); idx != -1 {
			path := cleanURL[idx+5:]
			if unescaped, err := url.QueryUnescape(path); err == nil {
				initialPath = unescaped
			}
		}

		if idx := strings.Index(cleanURL, "filter="); idx != -1 {
			fType := cleanURL[idx+7:]
			if ampIdx := strings.Index(fType, "&"); ampIdx != -1 {
				fType = fType[:ampIdx]
			}
			filterType = fType
		}

		pickFileAndSavePath(initialPath, filterType)
	} else if strings.HasPrefix(cleanURL, "pick-dir") {
		var initialDir string
		if idx := strings.Index(cleanURL, "path="); idx != -1 {
			path := cleanURL[idx+5:]
			if unescaped, err := url.QueryUnescape(path); err == nil {
				initialDir = unescaped
			}
		}
		pickDirAndSavePath(initialDir)
	}
}

// ---------------- Диалоги и утилиты ----------------

func pickFileAndSavePath(initialPath string, filterType string) {
	path, err := openFileDialog(initialPath, filterType)
	if err != nil || path == "" {
		return
	}
	savePickedPath(path)
}

func pickDirAndSavePath(initialDir string) {
	path, err := openDirDialog(initialDir)
	if err != nil || path == "" {
		return
	}
	savePickedPath(path)
}

func savePickedPath(path string) {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return
	}
	dir := filepath.Join(appData, "ProjectManager")
	_ = os.MkdirAll(dir, 0755)
	out := filepath.Join(dir, "picked_path.txt")
	_ = os.WriteFile(out, []byte(path), 0644)
}
