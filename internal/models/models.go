package models

type KnownIngredient struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DefaultUnit string `json:"defaultUnit"`
}

type Ingredient struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
	Unit  string `json:"unit"`
}

type Recipe struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Description  string       `json:"description"`
	Ingredients  []Ingredient `json:"ingredients"`
	Instructions string       `json:"instructions"`
	CookTimeMin  int          `json:"cookTimeMin"`
	ImageEmoji   string       `json:"imageEmoji"`
}

type PantryItem struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
	Unit  string `json:"unit"`
}

type SuggestedRecipe struct {
	Recipe             Recipe       `json:"recipe"`
	MatchPercent       float64      `json:"matchPercent"`
	HaveIngredients    []Ingredient `json:"haveIngredients"`
	MissingIngredients []Ingredient `json:"missingIngredients"`
}

type ScanResult struct {
	Recognized   []Ingredient `json:"recognized"`
	Unrecognized []string     `json:"unrecognized"`
}

type Discount struct {
	Name      string  `json:"name"`
	Mechanism string  `json:"mechanism"`
	PriceNow  float64 `json:"priceNow"`
	PriceWas  float64 `json:"priceWas"`
}
