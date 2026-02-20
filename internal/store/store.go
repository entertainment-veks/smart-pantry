package store

import (
	"database/sql"
	"log"
	"math"
	"sort"
	"strings"

	_ "modernc.org/sqlite"

	"inovation-pantry/internal/models"
)

type Store struct {
	db          *sql.DB
	recipes     []models.Recipe
	ingredients []models.KnownIngredient
	ingOrder    map[string]int
	ingUnit     map[string]string // ingredient name -> default unit
}

func Open(dbPath string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS pantry (
		name  TEXT PRIMARY KEY,
		count INTEGER NOT NULL CHECK(count > 0),
		unit  TEXT NOT NULL DEFAULT 'pcs'
	)`)
	if err != nil {
		return nil, err
	}
	// Migration: add unit column if it doesn't exist yet
	db.Exec(`ALTER TABLE pantry ADD COLUMN unit TEXT NOT NULL DEFAULT 'pcs'`)

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS discount_cache (
		week_start TEXT PRIMARY KEY,
		data       TEXT NOT NULL
	)`)
	if err != nil {
		return nil, err
	}
	return db, nil
}

func New(db *sql.DB, recipes []models.Recipe, ingredients []models.KnownIngredient) *Store {
	s := &Store{
		db:          db,
		recipes:     recipes,
		ingredients: ingredients,
		ingOrder:    make(map[string]int, len(ingredients)),
		ingUnit:     make(map[string]string, len(ingredients)),
	}
	for i, ing := range ingredients {
		key := strings.ToLower(strings.TrimSpace(ing.Name))
		s.ingOrder[key] = i
		s.ingUnit[key] = ing.DefaultUnit
	}
	return s
}

// DefaultUnit returns the canonical unit for a known ingredient name.
func (s *Store) DefaultUnit(name string) string {
	if u, ok := s.ingUnit[strings.ToLower(strings.TrimSpace(name))]; ok {
		return u
	}
	return "pcs"
}

// Seed inserts default pantry items only if the pantry is currently empty.
func (s *Store) Seed(items []models.PantryItem) {
	var count int
	s.db.QueryRow(`SELECT COUNT(*) FROM pantry`).Scan(&count)
	if count > 0 {
		return
	}
	for _, item := range items {
		key := strings.ToLower(strings.TrimSpace(item.Name))
		if key == "" || item.Count <= 0 {
			continue
		}
		unit := item.Unit
		if unit == "" {
			unit = s.DefaultUnit(key)
		}
		s.db.Exec(`INSERT INTO pantry(name, count, unit) VALUES(?, ?, ?)
			ON CONFLICT(name) DO UPDATE SET count = count + excluded.count`, key, item.Count, unit)
	}
	log.Printf("Pantry seeded with %d items", len(items))
}

// --- Ingredient operations ---

func (s *Store) GetIngredients() []models.KnownIngredient {
	return s.ingredients
}

// --- Pantry operations ---

func (s *Store) GetPantryItems() []models.PantryItem {
	rows, err := s.db.Query(`SELECT name, count, unit FROM pantry`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var items []models.PantryItem
	for rows.Next() {
		var item models.PantryItem
		rows.Scan(&item.Name, &item.Count, &item.Unit)
		items = append(items, item)
	}

	maxOrder := len(s.ingredients)
	sort.Slice(items, func(i, j int) bool {
		oi, oki := s.ingOrder[items[i].Name]
		oj, okj := s.ingOrder[items[j].Name]
		if !oki {
			oi = maxOrder
		}
		if !okj {
			oj = maxOrder
		}
		if oi != oj {
			return oi < oj
		}
		return items[i].Name < items[j].Name
	})
	return items
}

func (s *Store) AddPantryItem(name string, count int, unit string) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" || count <= 0 {
		return
	}
	if unit == "" {
		unit = s.DefaultUnit(key)
	}
	s.db.Exec(`INSERT INTO pantry(name, count, unit) VALUES(?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET count = count + excluded.count, unit = excluded.unit`, key, count, unit)
}

func (s *Store) RemovePantryItem(name string) {
	key := strings.ToLower(strings.TrimSpace(name))
	s.db.Exec(`DELETE FROM pantry WHERE name = ?`, key)
}

func (s *Store) CookRecipe(ingredients []models.Ingredient) {
	for _, ing := range ingredients {
		key := strings.ToLower(strings.TrimSpace(ing.Name))
		s.db.Exec(`UPDATE pantry SET count = count - ? WHERE name = ? AND unit = ?`, ing.Count, key, ing.Unit)
		s.db.Exec(`DELETE FROM pantry WHERE name = ? AND count <= 0`, key)
	}
}

// --- Recipe operations ---

func (s *Store) GetRecipes() []models.Recipe {
	out := make([]models.Recipe, len(s.recipes))
	copy(out, s.recipes)
	return out
}

func (s *Store) SuggestRecipes() []models.SuggestedRecipe {
	rows, err := s.db.Query(`SELECT name, count, unit FROM pantry`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	type entry struct {
		count int
		unit  string
	}
	pantry := make(map[string]entry)
	for rows.Next() {
		var name, unit string
		var count int
		rows.Scan(&name, &count, &unit)
		pantry[name] = entry{count, unit}
	}

	suggestions := make([]models.SuggestedRecipe, 0, len(s.recipes))
	for _, recipe := range s.recipes {
		have := make([]models.Ingredient, 0)
		missing := make([]models.Ingredient, 0)

		for _, ing := range recipe.Ingredients {
			key := strings.ToLower(strings.TrimSpace(ing.Name))
			p, ok := pantry[key]
			if ok && p.unit == ing.Unit && p.count >= ing.Count {
				have = append(have, ing)
			} else {
				missing = append(missing, ing)
			}
		}

		total := len(recipe.Ingredients)
		pct := 0.0
		if total > 0 {
			pct = math.Round(float64(len(have)) / float64(total) * 100)
		}

		suggestions = append(suggestions, models.SuggestedRecipe{
			Recipe:             recipe,
			MatchPercent:       pct,
			HaveIngredients:    have,
			MissingIngredients: missing,
		})
	}

	sort.SliceStable(suggestions, func(i, j int) bool {
		return suggestions[i].MatchPercent > suggestions[j].MatchPercent
	})
	return suggestions
}
