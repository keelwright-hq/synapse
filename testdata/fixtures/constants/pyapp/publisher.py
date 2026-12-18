from topics import ORDERS_TOPIC
import topics


def publish(bus, order):
    bus.send(ORDERS_TOPIC, order)


def republish(bus, order):
    bus.send(topics.ORDERS_TOPIC, order)
