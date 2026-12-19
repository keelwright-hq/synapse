// Package model under internal/ shares its name and its Invoice type with
// the root model/ package. nested/ imports this one, so its uses link here.
package model

type Invoice struct{ Total int }
