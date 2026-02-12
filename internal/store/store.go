package store

import (
	"math"
	"sort"
	"strings"
	"sync"

	"inovation-pantry/internal/models"
)

type Store struct {
	mu          sync.RWMutex
	pantry      map[string]int // ingredient name (lowercase) -> count
	recipes     []models.Recipe
	ingredients []models.KnownIngredient
	ingOrder    map[string]int // ingredient name -> position in ingredients list
}

func New(initialPantry []models.PantryItem, recipes []models.Recipe, ingredients []models.KnownIngredient) *Store {
	s := &Store{
		pantry:       make(map[string]int),
		recipes:      recipes,
		ingredients:  ingredients,
		ingOrder:     make(map[string]int, len(ingredients)),
	}
	for i, ing := range ingredients {
		s.ingOrder[strings.ToLower(strings.TrimSpace(ing.Name))] = i
	}
	for _, item := range initialPantry {
		key := strings.ToLower(strings.TrimSpace(item.Name))
		if key != "" && item.Count > 0 {
			s.pantry[key] = item.Count
		}
	}
	return s
}

// --- Ingredient operations ---

func (s *Store) GetIngredients() []models.KnownIngredient {
	return s.ingredients
}

// --- Pantry operations ---

func (s *Store) GetPantryItems() []models.PantryItem {
	s.mu.RLock()
	defer s.mu.RUnlock()

	items := make([]models.PantryItem, 0, len(s.pantry))
	for name, count := range s.pantry {
		items = append(items, models.PantryItem{Name: name, Count: count})
	}
	maxOrder := len(s.ingredients)
	sort.Slice(items, func(i, j int) bool {
		oi, oki := s.ingOrder[items[i].Name]
		oj, okj := s.ingOrder[items[j].Name]
		if !oki { oi = maxOrder }
		if !okj { oj = maxOrder }
		if oi != oj { return oi < oj }
		return items[i].Name < items[j].Name
	})
	return items
}

func (s *Store) AddPantryItem(name string, count int) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" || count <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pantry[key] = s.pantry[key] + count
}

func (s *Store) RemovePantryItem(name string) {
	key := strings.ToLower(strings.TrimSpace(name))
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pantry, key)
}

// CookRecipe subtracts ingredient counts from the pantry. Removes items that reach 0.
func (s *Store) CookRecipe(ingredients []models.Ingredient) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ing := range ingredients {
		key := strings.ToLower(strings.TrimSpace(ing.Name))
		cur, ok := s.pantry[key]
		if !ok {
			continue
		}
		remaining := cur - ing.Count
		if remaining <= 0 {
			delete(s.pantry, key)
		} else {
			s.pantry[key] = remaining
		}
	}
}

// --- Recipe operations ---

func (s *Store) GetRecipes() []models.Recipe {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]models.Recipe, len(s.recipes))
	copy(out, s.recipes)
	return out
}

func (s *Store) SuggestRecipes() []models.SuggestedRecipe {
	s.mu.RLock()
	defer s.mu.RUnlock()

	suggestions := make([]models.SuggestedRecipe, 0, len(s.recipes))

	for _, recipe := range s.recipes {
		have := make([]models.Ingredient, 0)
		missing := make([]models.Ingredient, 0)

		for _, ing := range recipe.Ingredients {
			key := strings.ToLower(strings.TrimSpace(ing.Name))
			pantryCount, ok := s.pantry[key]
			if ok && pantryCount >= ing.Count {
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

