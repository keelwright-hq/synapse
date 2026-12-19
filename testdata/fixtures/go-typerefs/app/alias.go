package app

import md "example.com/shop/model"

func useAlias(v string) bool { return md.Status(v) == "" }
