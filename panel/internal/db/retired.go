package db

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TrafficRetired is counted user traffic that is no longer on any user's
// counters: users that were deleted and usage that was reset (by an admin or
// by the user's periodic reset). It is kept per owning admin (0 = users
// owned by no sub-admin) so the lifetime total, overall or per admin, keeps
// it after the counters are gone.
type TrafficRetired struct {
	AdminID int64 `gorm:"column:admin_id;primaryKey;autoIncrement:false"`
	Up      int64
	Down    int64
}

// TableName pins the table name.
func (TrafficRetired) TableName() string { return "traffic_retired" }

// RetireTraffic adds usage taken off a user's counters to the lifetime
// tally of its owner (nil = no sub-admin). Call it in the same transaction
// that zeroes or deletes the counters.
func RetireTraffic(tx *gorm.DB, adminID *int64, up, down int64) error {
	if up < 0 {
		up = 0
	}
	if down < 0 {
		down = 0
	}
	if up == 0 && down == 0 {
		return nil
	}
	var owner int64
	if adminID != nil {
		owner = *adminID
	}
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "admin_id"}},
		DoUpdates: clause.Assignments(map[string]any{
			"up":   gorm.Expr("traffic_retired.up + ?", up),
			"down": gorm.Expr("traffic_retired.down + ?", down),
		}),
	}).Create(&TrafficRetired{AdminID: owner, Up: up, Down: down}).Error
}

// RetiredTotals returns the retired traffic of every admin together, or of
// one admin when owner is not nil (0 = users owned by no sub-admin).
func RetiredTotals(gdb *gorm.DB, owner *int64) (up, down int64, err error) {
	var r struct{ Up, Down int64 }
	q := gdb.Model(&TrafficRetired{})
	if owner != nil {
		q = q.Where("admin_id = ?", *owner)
	}
	err = q.Select("COALESCE(SUM(up), 0) AS up, COALESCE(SUM(down), 0) AS down").Scan(&r).Error
	return r.Up, r.Down, err
}
