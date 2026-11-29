package main

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"time"
)

func main() {
	http.HandleFunc("/reports/api/database/users", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{
				{"id": 1, "username": "ivanov", "longname": "Иванов И.И.", "city": "Москва", "email": "ivanov@test.ru", "is_admin": false, "is_blocked": false, "department_id": 1},
				{"id": 2, "username": "petrov", "longname": "Петров П.П.", "city": "СПб", "email": "petrov@test.ru", "is_admin": false, "is_blocked": false, "department_id": 2},
				{"id": 3, "username": "sidorov", "longname": "Сидоров С.С.", "city": "Казань", "email": "sidorov@test.ru", "is_admin": false, "is_blocked": false, "department_id": 3},
			},
		})
	})

	http.HandleFunc("/reports/api/database/departments", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{
				{"id": 1, "short_name": "ПОиПНР", "name": "Отдел ПО и ПНР", "work_kind_default": "ППО"},
				{"id": 2, "short_name": "ПО", "name": "Проектный отдел", "work_kind_default": "ПИР"},
				{"id": 3, "short_name": "МО", "name": "Монтажный отдел", "work_kind_default": "СМР"},
				{"id": 4, "short_name": "ПНР", "name": "Отдел ПНР", "work_kind_default": "ПНР"},
				{"id": 5, "short_name": "ССТ", "name": "Сборочный сектор", "work_kind_default": "Сборка"},
				{"id": 6, "short_name": "ОСО", "name": "Отдел сервиса", "work_kind_default": "ТО"},
			},
		})
	})

	http.HandleFunc("/reports/api/database/worktypes", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{
				{"id": 0, "name": "Офис", "calculate_hours": true},
				{"id": 1, "name": "Командировка", "calculate_hours": true},
				{"id": 2, "name": "Удаленная работа", "calculate_hours": true},
			},
		})
	})

	http.HandleFunc("/reports/api/database/projects", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{
				{"prj_id": "6666", "description": "Договор 6666"},
			},
		})
	})

	http.HandleFunc("/reports/api/database/reports", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		// 1. Парсим параметры
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit == 0 {
			limit = 100
		}

		prjQuery := r.URL.Query().Get("prj_id")
		userIDQuery := r.URL.Query().Get("userid")
		deptIDQuery := r.URL.Query().Get("department_id")
		workTypeQuery := r.URL.Query().Get("work_type")
		workKindQuery := r.URL.Query().Get("work_kind")
		stageQuery := r.URL.Query().Get("prj_stage")
		fromStr := r.URL.Query().Get("from")
		toStr := r.URL.Query().Get("to")

		var fromTime, toTime time.Time
		if fromStr != "" {
			fromTime, _ = time.Parse("2006-01-02", fromStr)
		}
		if toStr != "" {
			toTime, _ = time.Parse("2006-01-02", toStr)
		}

		if prjQuery != "" && prjQuery != "6666" {
			json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "total": 0, "limit": limit, "offset": offset})
			return
		}

		var allItems []map[string]any
		now := time.Now()
		idCounter := 1000

		// Генерируем данные за 3 месяца с разными этапами и работами
		monthConfigs := []struct {
			MonthOffset int
			Stage, WK   string
			WorkType    int
			DeptID      int
			UserID      int
			Days        int
		}{
			// Текущий месяц (m=0)
			{0, "1", "ПИР", 0, 2, 2, 3},    // 3 дня, Офис, ПО, Петров
			{0, "3", "ПНР", 1, 4, 3, 5},    // 5 дней, Командировка, ПНР, Сидоров
			{0, "5", "Сборка", 2, 5, 1, 2}, // 2 дня, Удаленка, ССТ, Иванов

			// Прошлый месяц (m=1)
			{1, "1", "ППО", 0, 1, 1, 4}, // 4 дня, Офис, ПОиПНР, Иванов
			{1, "2", "СМР", 1, 3, 3, 6}, // 6 дней, Командировка, МО, Сидоров
			{1, "4", "ТО", 2, 6, 2, 1},  // 1 день, Удаленка, ОСО, Петров

			// Позапрошлый месяц (m=2)
			{2, "3", "ПИР", 0, 2, 2, 8},    // 8 дней, Офис, ПО, Петров
			{2, "2", "СМР", 1, 3, 3, 2},    // 2 дня, Командировка, МО, Сидоров
			{2, "5", "Сборка", 0, 5, 1, 3}, // 3 дня, Офис, ССТ, Иванов
		}

		for _, cfg := range monthConfigs {
			monthDate := now.AddDate(0, -cfg.MonthOffset, 0)

			// Фильтр по датам
			monthStart := time.Date(monthDate.Year(), monthDate.Month(), 1, 0, 0, 0, 0, time.Local)
			monthEnd := monthStart.AddDate(0, 1, -1)
			if !fromTime.IsZero() && monthEnd.Before(fromTime) {
				continue
			}
			if !toTime.IsZero() && monthStart.After(toTime) {
				continue
			}

			// Фильтры
			if userIDQuery != "" && userIDQuery != strconv.Itoa(cfg.UserID) {
				continue
			}
			if deptIDQuery != "" && deptIDQuery != strconv.Itoa(cfg.DeptID) {
				continue
			}
			if workTypeQuery != "" && workTypeQuery != strconv.Itoa(cfg.WorkType) {
				continue
			}
			if workKindQuery != "" && workKindQuery != cfg.WK {
				continue
			}
			if stageQuery != "" && stageQuery != cfg.Stage {
				continue
			}

			// Генерация дней
			for d := 1; d <= cfg.Days; d++ {
				// Раскидываем дни по месяцу, чтобы не выходили за границы
				dayNum := d * 3
				if dayNum > 28 {
					dayNum = 28
				}

				start := time.Date(monthDate.Year(), monthDate.Month(), dayNum, 9, 0, 0, 0, time.Local)
				end := start.Add(8 * time.Hour) // 8 часов = 1 день

				allItems = append(allItems, map[string]any{
					"id":          idCounter,
					"userid":      cfg.UserID,
					"prj_id":      "6666",
					"work_type":   cfg.WorkType,
					"start_time":  start.Format("2006-01-02T15:04:05"),
					"end_time":    end.Format("2006-01-02T15:04:05"),
					"description": "Тестовая запись " + cfg.WK,
					"timestamp":   now.Format("2006-01-02T15:04:05"),
					"work_kind":   cfg.WK,
					"prj_stage":   cfg.Stage,
				})
				idCounter++
			}
		}

		// Пагинация
		total := len(allItems)
		endIdx := offset + limit
		if endIdx > total {
			endIdx = total
		}

		var pagedItems []map[string]any
		if offset < total {
			pagedItems = allItems[offset:endIdx]
		} else {
			pagedItems = []map[string]any{}
		}

		json.NewEncoder(w).Encode(map[string]any{
			"items":  pagedItems,
			"total":  total,
			"limit":  limit,
			"offset": offset,
		})
	})

	http.HandleFunc("/reports/api/database/reports/update-work", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]any{"updated": 1, "failed": []any{}})
	})

	log.Println("Mock Reports API starting on :8001...")
	log.Fatal(http.ListenAndServe(":8001", nil))
}
