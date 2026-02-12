package handlers

import (
	"net/http"

	"inovation-pantry/internal/discount"
)

type DiscountHandler struct {
	Fetcher *discount.Fetcher
}

func (h *DiscountHandler) List(w http.ResponseWriter, r *http.Request) {
	discounts := h.Fetcher.GetDiscounts()
	writeJSON(w, http.StatusOK, discounts)
}
