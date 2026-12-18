package shop.events

class Shipper {
    fun ship() {
        send(Topics.SHIPPED)
        send(TOP_TOPIC)
        send(Order.KIND)
    }

    fun shadowParam(TOP_TOPIC: String) {
        send(TOP_TOPIC)
    }

    fun shadowLocal() {
        val TOP_TOPIC = "local.kt"
        send(TOP_TOPIC)
    }

    fun send(topic: String) {}
}
