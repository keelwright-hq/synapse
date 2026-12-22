package shop;

import java.util.List;
import shop.items.Item;
import shop.store.SqlItemRepository;

public class FakeItemRepository extends SqlItemRepository {
    public List<Item> all() { return null; }
}
