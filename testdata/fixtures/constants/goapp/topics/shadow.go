package topics

type opt struct{ internal string }

// Shadow's parameter and the struct key are not the constant.
func Shadow(internal string) opt {
	return opt{internal: internal}
}

// MapKey's map key is the constant.
func MapKey() map[string]int {
	return map[string]int{internal: 1}
}
