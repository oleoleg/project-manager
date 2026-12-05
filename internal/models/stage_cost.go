package models

import "time"

type StageCost struct {
	GUID           string
	StageGUID      string
	WorkKind       string
	WorkSale       float64 // было: Cost
	FOTPlan        float64
	LaborDays      float64
	RatePerDay     float64
	TravelExpenses float64
	EquipmentSale  float64
	EquipmentCost  float64
	Subcontract    float64
	Commission     float64
	OtherExpenses  float64
	CalcField      string // Поле, которое вычисляется автоматически (fot_plan, labor_days, rate_per_day)
	CreatedAt      time.Time
	UpdatedAt      time.Time
}
