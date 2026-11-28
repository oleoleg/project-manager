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

		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit == 0 {
			limit = 100
		}

		prjQuery := r.URL.Query().Get("prj_id")
		if prjQuery != "" && prjQuery != "6666" {
			json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "total": 0, "limit": limit, "offset": offset})
			return
		}

		var items []map[string]any
		now := time.Now()

		// Генерируем данные за предыдущие 3 месяца (включая текущий)
		// Для теста сгенерируем 5 записей в каждом месяце
		idCounter := 1000

		for m := 0; m < 2; m++ {
			monthDate := now.AddDate(0, -m, 0)
			for d := 1; d <= 5; d++ {
				// Генерируем записи с разными этапами и видами работ
				stageWk := []struct{ Stage, WK string }{
					{"1", "ПИР"}, {"1", "ППО"}, {"2", "СМР"},
					{"3", "ПИР"}, {"3", "ПНР"}, {"4", "ТО"}, {"5", "Сборка"},
				}

				// Берем один вариант из списка по кругу
				sw := stageWk[d%len(stageWk)]

				start := time.Date(monthDate.Year(), monthDate.Month(), d*3, 9, 0, 0, 0, time.Local)
				end := start.Add(8 * time.Hour) // 8 часов = 1 день

				items = append(items, map[string]any{
					"id":          idCounter,
					"userid":      (d % 3) + 1,
					"prj_id":      "6666",
					"work_type":   0,
					"start_time":  start.Format("2006-01-02T15:04:05"),
					"end_time":    end.Format("2006-01-02T15:04:05"),
					"description": "Тестовая запись",
					"timestamp":   now.Format("2006-01-02T15:04:05"),
					"work_kind":   sw.WK,
					"prj_stage":   sw.Stage,
				})
				idCounter++
			}
		}

		for m := 1; m < 3; m++ {
			monthDate := now.AddDate(0, -m, 0)
			for d := 1; d <= 6; d++ {
				// Генерируем записи с разными этапами и видами работ
				stageWk := []struct{ Stage, WK string }{
					{"3", "ПНР"}, {"4", "ТО"}, {"5", "Сборка"},
				}

				// Берем один вариант из списка по кругу
				sw := stageWk[d%len(stageWk)]

				start := time.Date(monthDate.Year(), monthDate.Month(), d*3, 9, 0, 0, 0, time.Local)
				end := start.Add(8 * time.Hour) // 8 часов = 1 день

				items = append(items, map[string]any{
					"id":          idCounter,
					"userid":      (d % 3) + 1,
					"prj_id":      "6666",
					"work_type":   0,
					"start_time":  start.Format("2006-01-02T15:04:05"),
					"end_time":    end.Format("2006-01-02T15:04:05"),
					"description": "Тестовая запись",
					"timestamp":   now.Format("2006-01-02T15:04:05"),
					"work_kind":   sw.WK,
					"prj_stage":   sw.Stage,
				})
				idCounter++
			}
		}

		json.NewEncoder(w).Encode(map[string]any{
			"items":  items,
			"total":  len(items),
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
