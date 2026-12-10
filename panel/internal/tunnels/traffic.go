package tunnels

import (
	"fmt"
	"sort"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/tunnel"
)

// Tunnel traffic: the entry server of a tunnel counts each forward's bytes
// (tunnel.Meter); the main server stores its own reads and the ones nodes
// send with their stats batches. Up is from the clients, down is to them.

// ForwardTraffic is one forward's all-time traffic.
type ForwardTraffic struct {
	Listen int    `json:"listen"`
	Proto  string `json:"proto"`
	Up     int64  `json:"up"`
	Down   int64  `json:"down"`
}

// TrafficTotals is a tunnel's all-time traffic.
type TrafficTotals struct {
	Up       int64            `json:"up"`
	Down     int64            `json:"down"`
	Forwards []ForwardTraffic `json:"forwards"`
}

// TrafficPoint is one bucket of a tunnel's history.
type TrafficPoint struct {
	T    time.Time `json:"t"`
	Up   int64     `json:"up"`
	Down int64     `json:"down"`
}

// ApplyTrafficTx stores what server srv counted. Only forwards of tunnels
// whose entry is srv are kept (a deleted tunnel's late bytes, or a batch
// from a server that is no longer the entry, are dropped).
func ApplyTrafficTx(tx *gorm.DB, srv int64, items []tunnel.Traffic, now time.Time) error {
	if len(items) == 0 {
		return nil
	}
	ids := map[int64]bool{}
	for _, it := range items {
		ids[it.ID] = true
	}
	var list []int64
	for id := range ids {
		list = append(list, id)
	}
	var mine []int64
	if err := tx.Model(&db.Tunnel{}).Where("id IN ? AND entry_node_id = ?", list, srv).Pluck("id", &mine).Error; err != nil {
		return err
	}
	ok := map[int64]bool{}
	for _, id := range mine {
		ok[id] = true
	}
	hour := now.UTC().Truncate(time.Hour)
	for _, it := range items {
		if !ok[it.ID] || (it.Up <= 0 && it.Down <= 0) || it.Up < 0 || it.Down < 0 {
			continue
		}
		if it.Proto != "tcp" && it.Proto != "udp" {
			continue
		}
		up := map[string]any{"up": gorm.Expr("up + ?", it.Up), "down": gorm.Expr("down + ?", it.Down)}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "tunnel_id"}, {Name: "listen"}, {Name: "proto"}},
			DoUpdates: clause.Assignments(up),
		}).Create(&db.TunnelTotal{TunnelID: it.ID, Listen: it.Listen, Proto: it.Proto, Up: it.Up, Down: it.Down}).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "tunnel_id"}, {Name: "listen"}, {Name: "proto"}, {Name: "t"}},
			DoUpdates: clause.Assignments(up),
		}).Create(&db.TunnelTraffic{TunnelID: it.ID, Listen: it.Listen, Proto: it.Proto, T: hour, Up: it.Up, Down: it.Down}).Error; err != nil {
			return err
		}
	}
	return nil
}

// StoreTraffic stores what the main server counted.
func (s *Service) StoreTraffic(items []tunnel.Traffic, now time.Time) error {
	if len(items) == 0 {
		return nil
	}
	return s.DB.Transaction(func(tx *gorm.DB) error { return ApplyTrafficTx(tx, 0, items, now) })
}

// deleteTraffic removes a tunnel's traffic rows.
func deleteTraffic(tx *gorm.DB, id int64) error {
	if err := tx.Where("tunnel_id = ?", id).Delete(&db.TunnelTotal{}).Error; err != nil {
		return err
	}
	return tx.Where("tunnel_id = ?", id).Delete(&db.TunnelTraffic{}).Error
}

// totalsAll returns every tunnel's totals (one query for the list).
func (s *Service) totalsAll() map[int64]*TrafficTotals {
	var rows []db.TunnelTotal
	s.DB.Order("tunnel_id, listen, proto").Find(&rows)
	out := map[int64]*TrafficTotals{}
	for _, r := range rows {
		t := out[r.TunnelID]
		if t == nil {
			t = &TrafficTotals{Forwards: []ForwardTraffic{}}
			out[r.TunnelID] = t
		}
		t.Up += r.Up
		t.Down += r.Down
		t.Forwards = append(t.Forwards, ForwardTraffic{Listen: r.Listen, Proto: r.Proto, Up: r.Up, Down: r.Down})
	}
	return out
}

// Totals returns one tunnel's all-time traffic.
func (s *Service) Totals(id int64) TrafficTotals {
	var rows []db.TunnelTotal
	s.DB.Where("tunnel_id = ?", id).Order("listen, proto").Find(&rows)
	t := TrafficTotals{Forwards: []ForwardTraffic{}}
	for _, r := range rows {
		t.Up += r.Up
		t.Down += r.Down
		t.Forwards = append(t.Forwards, ForwardTraffic{Listen: r.Listen, Proto: r.Proto, Up: r.Up, Down: r.Down})
	}
	return t
}

// History is a tunnel's traffic over the last days, one point per day
// (days <= 2: per hour), oldest first, with empty buckets filled; loc
// sets where a day starts.
type History struct {
	Bucket string         `json:"bucket"` // hour | day
	Points []TrafficPoint `json:"points"`
	Up     int64          `json:"up"`
	Down   int64          `json:"down"`
	// Forwards are the window's totals per forward.
	Forwards []ForwardTraffic `json:"forwards"`
}

// History returns a tunnel's traffic history (days 1..31).
func (s *Service) History(id int64, days int, now time.Time, loc *time.Location) (*History, error) {
	var n int64
	s.DB.Model(&db.Tunnel{}).Where("id = ?", id).Count(&n)
	if n == 0 {
		return nil, ErrNotFound
	}
	if days < 1 || days > 31 {
		return nil, verr("days", "days must be between 1 and 31")
	}
	if loc == nil {
		loc = time.UTC
	}
	h := &History{Bucket: "day", Points: []TrafficPoint{}, Forwards: []ForwardTraffic{}}
	var edges []time.Time
	if days <= 2 {
		h.Bucket = "hour"
		end := now.UTC().Truncate(time.Hour)
		for i := days*24 - 1; i >= 0; i-- {
			edges = append(edges, end.Add(-time.Duration(i)*time.Hour))
		}
	} else {
		l := now.In(loc)
		today := time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
		for i := days - 1; i >= 0; i-- {
			edges = append(edges, today.AddDate(0, 0, -i))
		}
	}
	var rows []db.TunnelTraffic
	if err := s.DB.Where("tunnel_id = ? AND t >= ?", id, edges[0].UTC()).Find(&rows).Error; err != nil {
		return nil, err
	}
	h.Points = make([]TrafficPoint, len(edges))
	for i, e := range edges {
		h.Points[i].T = e
	}
	fw := map[string]*ForwardTraffic{}
	for _, r := range rows {
		i := sort.Search(len(edges), func(i int) bool { return edges[i].After(r.T) }) - 1
		if i < 0 {
			continue
		}
		h.Points[i].Up += r.Up
		h.Points[i].Down += r.Down
		h.Up += r.Up
		h.Down += r.Down
		k := fmt.Sprintf("%d/%s", r.Listen, r.Proto)
		f := fw[k]
		if f == nil {
			f = &ForwardTraffic{Listen: r.Listen, Proto: r.Proto}
			fw[k] = f
		}
		f.Up += r.Up
		f.Down += r.Down
	}
	for _, f := range fw {
		h.Forwards = append(h.Forwards, *f)
	}
	sort.Slice(h.Forwards, func(i, j int) bool {
		if h.Forwards[i].Listen != h.Forwards[j].Listen {
			return h.Forwards[i].Listen < h.Forwards[j].Listen
		}
		return h.Forwards[i].Proto < h.Forwards[j].Proto
	})
	return h, nil
}
