package shop.orders;

import java.util.List;
import java.util.Map;
import shop.store.Store;
import shop.model.*;

public class OrderService {
    private final Store store;
    private Map<String, List<Order>> byCustomer;
    private shop.util.Clock clock;

    public OrderService(Store store) {
        this.store = store;
    }

    public Receipt place(Order order) {
        if (order.id == null) {
            return null;
        }
        Object s = Status.PAID;
        return new Receipt();
    }

    public void tagQualified(Parts.Header header) {
    }

    public void tagBare(Header header) {
    }

    public <Payload> Payload first(List<Payload> items) {
        return items.get(0);
    }
}
