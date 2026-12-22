package shop.items;

import java.util.List;

public interface ItemRepository extends Reader<Item, Long> {
    List<Item> all();

    void save(Item item);

    void save(Item item, boolean flush);

    void tag(String name);

    void tag(int id);

    void touch(Long id);

    void touch(Item item);
}
