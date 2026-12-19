package shop.billing

import shop.model.Order
import shop.store.Store

fun bill(order: Order, store: Store): Invoice {
    return Invoice(order, store)
}
