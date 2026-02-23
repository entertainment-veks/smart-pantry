package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"time"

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

	// Core tables
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS users (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		username      TEXT NOT NULL UNIQUE,
		password_hash TEXT NOT NULL,
		created_at    DATETIME DEFAULT CURRENT_TIMESTAMP
	)`)
	if err != nil {
		return nil, err
	}

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS sessions (
		token      TEXT PRIMARY KEY,
		user_id    INTEGER NOT NULL REFERENCES users(id),
		expires_at DATETIME NOT NULL
	)`)
	if err != nil {
		return nil, err
	}

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS events (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id    INTEGER,
		event_type TEXT NOT NULL,
		metadata   TEXT,
		ip         TEXT,
		user_agent TEXT,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`)
	if err != nil {
		return nil, err
	}

	// Pantry migration: add user_id support
	// Check if pantry exists with old schema (name as PK, no user_id)
	var hasUserID int
	db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('pantry') WHERE name='user_id'`).Scan(&hasUserID)

	if hasUserID == 0 {
		// Old schema or no table — create new schema and migrate
		_, err = db.Exec(`CREATE TABLE IF NOT EXISTS pantry_new (
			user_id INTEGER NOT NULL DEFAULT 0,
			name    TEXT NOT NULL,
			count   INTEGER NOT NULL CHECK(count > 0),
			unit    TEXT NOT NULL DEFAULT 'pcs',
			PRIMARY KEY (user_id, name)
		)`)
		if err != nil {
			return nil, err
		}
		// Migrate existing data (ignore if pantry doesn't exist yet)
		db.Exec(`INSERT OR IGNORE INTO pantry_new SELECT 0, name, count, unit FROM pantry`)
		db.Exec(`DROP TABLE IF EXISTS pantry`)
		_, err = db.Exec(`ALTER TABLE pantry_new RENAME TO pantry`)
		if err != nil {
			return nil, err
		}
	}

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS user_recipes (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id       INTEGER NOT NULL,
		name          TEXT NOT NULL,
		description   TEXT DEFAULT '',
		source        TEXT DEFAULT '',
		ingredients   TEXT NOT NULL DEFAULT '[]',
		instructions  TEXT DEFAULT '',
		cook_time_min INTEGER DEFAULT 0,
		image_emoji   TEXT DEFAULT '🍽️',
		created_at    DATETIME DEFAULT CURRENT_TIMESTAMP
	)`)
	if err != nil {
		return nil, err
	}

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS user_ingredients (
		user_id      INTEGER NOT NULL,
		name         TEXT NOT NULL,
		default_unit TEXT NOT NULL DEFAULT 'pcs',
		PRIMARY KEY (user_id, name)
	)`)
	if err != nil {
		return nil, err
	}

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

// Seed inserts demo pantry items for a user only if that user's pantry is empty.
func (s *Store) Seed(userID int, items []models.PantryItem) {
	var count int
	s.db.QueryRow(`SELECT COUNT(*) FROM pantry WHERE user_id = ?`, userID).Scan(&count)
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
		s.db.Exec(`INSERT INTO pantry(user_id, name, count, unit) VALUES(?, ?, ?, ?)
			ON CONFLICT(user_id, name) DO UPDATE SET count = count + excluded.count`, userID, key, item.Count, unit)
	}
	log.Printf("Pantry seeded for user %d with %d items", userID, len(items))
}

// --- Auth / session / event methods ---

func (s *Store) CreateUser(username, hash string) (int, error) {
	res, err := s.db.Exec(`INSERT INTO users(username, password_hash) VALUES(?, ?)`, username, hash)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	return int(id), err
}

func (s *Store) GetUserByUsername(username string) (id int, hash string, err error) {
	err = s.db.QueryRow(`SELECT id, password_hash FROM users WHERE username = ?`, username).Scan(&id, &hash)
	return
}

func (s *Store) GetUserByID(id int) (username string, err error) {
	err = s.db.QueryRow(`SELECT username FROM users WHERE id = ?`, id).Scan(&username)
	return
}

func (s *Store) CreateSession(token string, userID int, expires time.Time) error {
	_, err := s.db.Exec(`INSERT INTO sessions(token, user_id, expires_at) VALUES(?, ?, ?)`,
		token, userID, expires.UTC().Format("2006-01-02 15:04:05"))
	return err
}

// GetSessionUser returns the user ID for a valid, non-expired session token.
func (s *Store) GetSessionUser(token string) (int, error) {
	var userID int
	err := s.db.QueryRow(
		`SELECT user_id FROM sessions WHERE token = ? AND expires_at > datetime('now')`, token,
	).Scan(&userID)
	return userID, err
}

func (s *Store) DeleteSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token = ?`, token)
	return err
}

// LogEvent records an analytics event asynchronously (fire-and-forget).
func (s *Store) LogEvent(userID int, eventType, metadata, ip, ua string) {
	go func() {
		s.db.Exec(
			`INSERT INTO events(user_id, event_type, metadata, ip, user_agent) VALUES(?, ?, ?, ?, ?)`,
			userID, eventType, metadata, ip, ua,
		)
	}()
}

// GenerateToken creates a cryptographically random 64-char hex session token.
func GenerateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// --- Ingredient operations ---

// GetIngredients returns global ingredients (used internally / for AI scan).
func (s *Store) GetIngredients() []models.KnownIngredient {
	return s.ingredients
}

// GetAllIngredients returns global + the user's own custom ingredients.
func (s *Store) GetAllIngredients(userID int) []models.KnownIngredient {
	result := make([]models.KnownIngredient, len(s.ingredients))
	copy(result, s.ingredients)

	rows, err := s.db.Query(
		`SELECT name, default_unit FROM user_ingredients WHERE user_id = ? ORDER BY name`, userID)
	if err != nil {
		return result
	}
	defer rows.Close()
	for rows.Next() {
		var name, unit string
		rows.Scan(&name, &unit)
		result = append(result, models.KnownIngredient{
			ID: "custom", Name: name, DefaultUnit: unit, Custom: true,
		})
	}
	return result
}

// AddCustomIngredient saves a user-private ingredient. Returns error if name collides with global list.
func (s *Store) AddCustomIngredient(userID int, name, unit string) error {
	key := strings.ToLower(strings.TrimSpace(name))
	if _, exists := s.ingUnit[key]; exists {
		return fmt.Errorf("ingredient %q already exists in the global list", key)
	}
	if unit == "" {
		unit = "pcs"
	}
	_, err := s.db.Exec(
		`INSERT OR REPLACE INTO user_ingredients(user_id, name, default_unit) VALUES(?, ?, ?)`,
		userID, key, unit)
	return err
}

// RemoveCustomIngredient deletes a user's custom ingredient by name.
func (s *Store) RemoveCustomIngredient(userID int, name string) {
	key := strings.ToLower(strings.TrimSpace(name))
	s.db.Exec(`DELETE FROM user_ingredients WHERE user_id = ? AND name = ?`, userID, key)
}

// --- Pantry operations ---

func (s *Store) GetPantryItems(userID int) []models.PantryItem {
	rows, err := s.db.Query(`SELECT name, count, unit FROM pantry WHERE user_id = ?`, userID)
	if err != nil {
		return nil
	}
	defer rows.Close()

	items := make([]models.PantryItem, 0)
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

func (s *Store) AddPantryItem(userID int, name string, count int, unit string) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" || count <= 0 {
		return
	}
	if unit == "" {
		unit = s.DefaultUnit(key)
	}
	s.db.Exec(`INSERT INTO pantry(user_id, name, count, unit) VALUES(?, ?, ?, ?)
		ON CONFLICT(user_id, name) DO UPDATE SET count = count + excluded.count, unit = excluded.unit`,
		userID, key, count, unit)
}

func (s *Store) RemovePantryItem(userID int, name string) {
	key := strings.ToLower(strings.TrimSpace(name))
	s.db.Exec(`DELETE FROM pantry WHERE user_id = ? AND name = ?`, userID, key)
}

func (s *Store) CookRecipe(userID int, ingredients []models.Ingredient) {
	for _, ing := range ingredients {
		key := strings.ToLower(strings.TrimSpace(ing.Name))
		// Delete first when fully consumed (avoids CHECK(count>0) violation on UPDATE)
		s.db.Exec(`DELETE FROM pantry WHERE user_id = ? AND name = ? AND unit = ? AND count <= ?`,
			userID, key, ing.Unit, ing.Count)
		// Subtract for partial consumption (only runs if item still exists)
		s.db.Exec(`UPDATE pantry SET count = count - ? WHERE user_id = ? AND name = ? AND unit = ?`,
			ing.Count, userID, key, ing.Unit)
	}
}

// --- Recipe operations ---

func (s *Store) GetUserRecipes(userID int) []models.Recipe {
	rows, err := s.db.Query(`
		SELECT id, name, description, source, ingredients, instructions, cook_time_min, image_emoji
		FROM user_recipes WHERE user_id = ? ORDER BY id DESC`, userID)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var recipes []models.Recipe
	for rows.Next() {
		var r models.Recipe
		var dbID int64
		var ingsJSON string
		rows.Scan(&dbID, &r.Name, &r.Description, &r.Source, &ingsJSON, &r.Instructions, &r.CookTimeMin, &r.ImageEmoji)
		r.ID = fmt.Sprintf("u-%d", dbID)
		json.Unmarshal([]byte(ingsJSON), &r.Ingredients) //nolint
		recipes = append(recipes, r)
	}
	return recipes
}

func (s *Store) GetAllRecipes(userID int) []models.Recipe {
	result := make([]models.Recipe, len(s.recipes))
	copy(result, s.recipes)
	return append(result, s.GetUserRecipes(userID)...)
}

func (s *Store) AddUserRecipe(userID int, r models.Recipe) (int64, error) {
	if r.ImageEmoji == "" {
		r.ImageEmoji = "🍽️"
	}
	ingsJSON, _ := json.Marshal(r.Ingredients)
	res, err := s.db.Exec(`
		INSERT INTO user_recipes(user_id, name, description, source, ingredients, instructions, cook_time_min, image_emoji)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		userID, r.Name, r.Description, r.Source, string(ingsJSON), r.Instructions, r.CookTimeMin, r.ImageEmoji)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) DeleteUserRecipe(userID int, recipeID string) {
	id := strings.TrimPrefix(recipeID, "u-")
	s.db.Exec(`DELETE FROM user_recipes WHERE id = ? AND user_id = ?`, id, userID)
}

func (s *Store) SuggestRecipes(userID int) []models.SuggestedRecipe {
	rows, err := s.db.Query(`SELECT name, count, unit FROM pantry WHERE user_id = ?`, userID)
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

	suggestions := make([]models.SuggestedRecipe, 0)
	for _, recipe := range s.GetAllRecipes(userID) {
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
