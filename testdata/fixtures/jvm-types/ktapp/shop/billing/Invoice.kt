package shop.billing

import shop.model.Order
import shop.store.Store

class Invoice(val order: Order, private val store: Store) : Base() {
    fun total(lines: List<Line>): Long = lines.size.toLong()
}

data class Line(val sku: String)
