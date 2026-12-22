package shop.store;

import java.util.List;
import shop.items.Item;
import shop.items.ItemRepository;

public class SqlItemRepository implements ItemRepository {
    public List<Item> all() { return null; }

    public Item find(Long key) { return null; }

    public void save(Item item) {}

    public void save(Item item, boolean flush) {}

    public void tag(String name) {}

    public void tag(int id) {}

    public void touch(Long id) {}

    public void touch(Item item) {}
}
