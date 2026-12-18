package worker

import "example.com/goapp/topics"

var handlers = map[string]bool{topics.Paid: true}

func Handle(name string) bool {
	return name == topics.OrderCreated
}
