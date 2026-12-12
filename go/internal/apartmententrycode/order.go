// Package apartmententrycode orders an apartment's extra entry codes for guests:
// gate, building entrance, the TTLock apartment door, then garage, bike room, other
// (owner 2026-11-22, D5). Same type keeps the host's position order.
package apartmententrycode

import (
	"sort"
	"strconv"
	"strings"
)

type Row struct {
	Position int
	CodeType string
}

type Slot struct {
	Door bool
	Row  Row
}

var emitOrder = []string{"gate", "building_entrance", "garage", "bike_room", "other"}

// SlotKey returns the stable key for a slot in apartment.access_code_order ("door" or "1".."3").
func SlotKey(slot Slot) string {
	if slot.Door {
		return "door"
	}
	return strconv.Itoa(slot.Row.Position)
}

func EntryCodeGuestOrder(rows []Row, hasLock bool) []Slot {
	byType := make(map[string][]Row)
	for _, row := range rows {
		byType[row.CodeType] = append(byType[row.CodeType], row)
	}
	for typ := range byType {
		sort.SliceStable(byType[typ], func(i, j int) bool {
			return byType[typ][i].Position < byType[typ][j].Position
		})
	}
	out := make([]Slot, 0, len(rows)+1)
	for _, typ := range emitOrder {
		for _, row := range byType[typ] {
			out = append(out, Slot{Row: row})
		}
		if hasLock && typ == "building_entrance" {
			out = append(out, Slot{Door: true})
			hasLock = false
		}
	}
	if hasLock {
		out = append(out, Slot{Door: true})
	}
	return out
}

// EntryCodeGuestOrderCustom applies a host-chosen comma-separated slot order (e.g. "1,door,2")
// over the default arrival order. Unknown/missing keys are ignored and any new slots are appended
// in their default order.
func EntryCodeGuestOrderCustom(rows []Row, hasLock bool, customOrder string) []Slot {
	def := EntryCodeGuestOrder(rows, hasLock)
	customOrder = strings.TrimSpace(customOrder)
	if customOrder == "" || len(def) <= 1 {
		return def
	}
	byKey := make(map[string]Slot, len(def))
	for _, s := range def {
		byKey[SlotKey(s)] = s
	}
	used := make(map[string]bool, len(def))
	out := make([]Slot, 0, len(def))
	for _, raw := range strings.Split(customOrder, ",") {
		k := strings.TrimSpace(raw)
		if k == "" || used[k] {
			continue
		}
		if s, ok := byKey[k]; ok {
			out = append(out, s)
			used[k] = true
		}
	}
	for _, s := range def {
		k := SlotKey(s)
		if !used[k] {
			out = append(out, s)
			used[k] = true
		}
	}
	return out
}

// MoveSlot moves slotKey one step "up" or "down" in the current ordered slots and returns the
// new comma-separated order string.
func MoveSlot(rows []Row, hasLock bool, customOrder, slotKey, direction string) string {
	slots := EntryCodeGuestOrderCustom(rows, hasLock, customOrder)
	keys := make([]string, len(slots))
	idx := -1
	for i, s := range slots {
		keys[i] = SlotKey(s)
		if keys[i] == slotKey {
			idx = i
		}
	}
	if idx >= 0 {
		switch direction {
		case "up":
			if idx > 0 {
				keys[idx-1], keys[idx] = keys[idx], keys[idx-1]
			}
		case "down":
			if idx < len(keys)-1 {
				keys[idx], keys[idx+1] = keys[idx+1], keys[idx]
			}
		}
	}
	return strings.Join(keys, ",")
}

// CompactOrder removes deletedPos and shifts higher positions down by 1 in a saved custom order.
func CompactOrder(customOrder string, deletedPos int) string {
	customOrder = strings.TrimSpace(customOrder)
	if customOrder == "" {
		return ""
	}
	var out []string
	for _, raw := range strings.Split(customOrder, ",") {
		k := strings.TrimSpace(raw)
		if k == "" {
			continue
		}
		if k == "door" {
			out = append(out, k)
			continue
		}
		p, err := strconv.Atoi(k)
		if err != nil {
			continue
		}
		if p == deletedPos {
			continue
		}
		if p > deletedPos {
			p--
		}
		out = append(out, strconv.Itoa(p))
	}
	return strings.Join(out, ",")
}
