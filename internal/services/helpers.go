package services

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

// Вспомогательные функции для безопасного парсинга
func parseFloatSafe(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}

	// Убираем все символы, кроме цифр, минуса, точки и запятой
	var clean strings.Builder
	for _, r := range s {
		if (r >= '0' && r <= '9') || r == '-' || r == '.' || r == ',' {
			clean.WriteRune(r)
		}
	}

	res := clean.String()
	// Если есть и точки, и запятые (например, "1.000,50"),
	// то запятая — это десятичный разделитель, а точки — разделители тысяч.
	// Но чаще в русском Excel: "1 500,50" (запятая — десятичная).
	// В Go ParseFloat ожидает точку.
	res = strings.ReplaceAll(res, ",", ".")

	// Если после замены запятой на точку получилось несколько точек (например, "1.000.000"),
	// нужно оставить только последнюю (десятичную).
	parts := strings.Split(res, ".")
	if len(parts) > 2 {
		// Все, кроме последней части, склеиваем без точек
		integerPart := strings.Join(parts[:len(parts)-1], "")
		res = integerPart + "." + parts[len(parts)-1]
	}

	val, _ := strconv.ParseFloat(res, 64)
	return val
}

func getSafeString(row []string, idx int) string {
	if idx < len(row) {
		return strings.TrimSpace(row[idx])
	}
	return ""
}

func parseDateSafe(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("пустая дата")
	}

	// 1. Пробуем как число (Excel-формат)
	floatVal, errFloat := strconv.ParseFloat(s, 64)
	if errFloat == nil {
		t, err := excelize.ExcelDateToTime(floatVal, false)
		if err != nil {
			return time.Time{}, fmt.Errorf("ошибка конвертации Excel-даты: %w", err)
		}
		return t, nil
	}

	// 2. Пробуем как строку (разные форматы)
	layouts := []string{
		"02.01.2006",       // 15.11.2026
		"02.01.2006 15:04", // 15.11.2026 00:00
		"2006-01-02",       // 2026-11-15
		"2006-01-02 15:04:05",
		"2026/11/15",
		"02/01/2006", // 15/11/2026
		"01/02/2006", // 11/15/2026 (US)
		"01-02-06",   // 04-28-26 (US, короткий год)
		"01-02-2006", // 04-28-2026
		"02-01-06",   // 28-04-26
	}

	for _, layout := range layouts {
		t, err := time.Parse(layout, s)
		if err == nil {
			return t, nil
		}
	}

	return time.Time{}, fmt.Errorf("неверный формат даты '%s' (ожидается ДД.ММ.ГГГГ)", s)
}

// ParseDate — вспомогательный парсер формата input type="date" (YYYY-MM-DD).
func ParseDate(s string) *time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return nil
	}
	return &t
}
