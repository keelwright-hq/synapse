package shop.store;

import java.util.List;
import shop.items.Item;

public class CachedItemRepository extends SqlItemRepository {
    @Override
    public List<Item> all() { return null; }

    private void warm() {}
}
