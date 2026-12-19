package app

import "example.com/shop/model"

// Service has a field of another package's type and an embedded type.
type Service struct {
	orders []model.Order
	Cache
}

type Cache struct{}

type Handler interface {
	Handle(model.Line) error
}

type status string

func New() *Service { return &Service{} }

func Parse(s string) model.Status { return model.Status(s) }

func (s *Service) Total(o model.Order) int {
	l := model.Line{}
	_ = l
	return len(s.orders)
}

func Generic[T any](v T) T { return v }

func toStatus(v string) bool { return status(v) == "ok" }
