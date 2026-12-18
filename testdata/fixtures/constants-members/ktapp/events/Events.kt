package shop.events

const val TOP_TOPIC = "kotlin.top"

object Topics {
    const val SHIPPED = "orders.shipped"
    val LABEL = "label.v1"
    var MUTABLE = "mutable"
    val TEMPLATE = "orders.$LABEL"
}

class Order {
    companion object {
        const val KIND = "order.kind"
    }
    val instance = "instance"
}
