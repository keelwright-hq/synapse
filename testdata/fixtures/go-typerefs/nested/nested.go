package nested

import "example.com/shop/internal/model"

func Bill(i model.Invoice) int { return i.Total }

// Order is declared in model/ but not in internal/model, the package this
// file imports, so this use links nowhere.
func Ship(o model.Order) {}
