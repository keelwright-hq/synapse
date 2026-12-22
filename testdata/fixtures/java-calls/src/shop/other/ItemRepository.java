package shop.other;

// Same name, another package: nothing under shop.web uses it.
public interface ItemRepository {
    void all();

    void purge();
}
