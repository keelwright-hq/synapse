package topics

// OrderCreated is published when an order is placed.
const OrderCreated = "orders.created.v2"

const (
	Paid     string = "billing.paid"
	internal        = "internal.only"
	Count           = 3
)

func Internal() string { return internal }
