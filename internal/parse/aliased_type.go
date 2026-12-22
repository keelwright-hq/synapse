package parse

import "strings"

// aliasMark separates a type's name from the target of the using alias it was
// written through, in recorded C# type names.
const aliasMark = "@"

// AliasedType is the recorded name of a type used through a C# using alias:
// Plan@Shop.Premium.Plan for a use of P under `using P = Shop.Premium.Plan;`.
// Carrying the target on each use keeps it apart from other types called Plan
// that the same file uses. A target without a namespace (`using P = Plan;`)
// is the type that the plain name means in the file, and is recorded as such.
func AliasedType(target string) string {
	if !strings.Contains(target, ".") {
		return target
	}
	return lastDotted(target) + aliasMark + target
}

// SplitAliasedType returns a recorded type name's plain name, and the alias
// target when it was used through a using alias ("" otherwise).
func SplitAliasedType(name string) (leaf, target string) {
	leaf, target, _ = strings.Cut(name, aliasMark)
	return leaf, target
}

// TypeLeaf is the plain name of a recorded type name.
func TypeLeaf(name string) string {
	leaf, _ := SplitAliasedType(name)
	return leaf
}
