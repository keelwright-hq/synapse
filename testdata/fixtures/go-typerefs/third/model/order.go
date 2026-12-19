// Package model here has the same name and types as shop/model, but app
// does not import it, so app's uses must not link to it.
package model

type Order struct{ Ref int }

type Line struct{}
