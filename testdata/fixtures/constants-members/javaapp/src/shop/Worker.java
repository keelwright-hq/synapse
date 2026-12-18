package shop;

import static shop.Topics.PAYMENT;

import java.util.List;

public class Worker {
    private List<String> list;

    void handle() { send(Topics.ORDER_CREATED); send(PAYMENT); }

    void keys() { cache(Keys.CACHE_KEY); }

    // Parameter, lambda parameter, local and loop variable named like the
    // constant are not uses of Topics.PAYMENT.
    void shadowParam(String PAYMENT) { send(PAYMENT); }
    void shadowLambda() { list.forEach(PAYMENT -> send(PAYMENT)); }
    void shadowLocal() { final String PAYMENT = "local"; send(PAYMENT); }
    void shadowLoop() { for (String PAYMENT : list) { send(PAYMENT); } }

    void send(String topic) {}
    void cache(String key) {}
}
