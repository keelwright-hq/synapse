package shop.items;

public interface Reader<T, K> {
    T find(K key);
}
