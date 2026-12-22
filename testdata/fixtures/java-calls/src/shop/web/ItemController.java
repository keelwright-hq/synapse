package shop.web;

import java.util.List;
import java.util.function.Supplier;
import shop.items.Item;
import shop.items.ItemRepository;
import shop.store.CachedItemRepository;

public class ItemController extends BaseController {
    private final ItemRepository repo;
    private final List<Item> list;

    ItemController(ItemRepository repo, List<Item> list) {
        this.repo = repo;
        this.list = list;
    }

    void viaField() { repo.all(); }

    void viaThis() { this.repo.all(); }

    void viaParameter(ItemRepository items) { items.all(); }

    void viaLocal(Object o) {
        ItemRepository local = (ItemRepository) o;
        local.all();
    }

    void viaLambda(Supplier<Item> s) { run(() -> repo.all()); }

    void viaLoop(List<ItemRepository> all) {
        for (ItemRepository each : all) each.all();
    }

    void viaPattern(Object o) {
        if (o instanceof ItemRepository found) found.all();
    }

    void viaInheritedField() { inherited.all(); }

    void viaClass(CachedItemRepository cached) { cached.all(); }

    void viaVarNew() {
        var fresh = new CachedItemRepository();
        fresh.all();
    }

    void inheritedMethod() { repo.find(1L); }

    void oneArgument(Item item) { repo.save(item); }

    void twoArguments(Item item) { repo.save(item, true); }

    void byArgumentType() { repo.tag("new"); }

    void tie() { repo.touch(load()); }

    // None of these call ItemRepository.all().

    void shadowed(List<Item> repo) { repo.all(); }

    void lambdaShadow() { run(repo -> repo.all()); }

    void chained() { repo.find(1L).all(); }

    void array(ItemRepository[] many) { many.all(); }

    <ItemRepository> void typeParameter(ItemRepository generic) { generic.all(); }

    void privateInSupertype() { hidden.all(); }

    void library() { list.all(); }

    void siblingBlocks(Object o) {
        { ItemRepository x = null; }
        { List<Item> x = null; x.all(); }
    }

    void notDeclared() { repo.purge(); }

    void anonymous() {
        new Runnable() {
            List<Item> repo;

            public void run() { repo.all(); this.repo.all(); }
        };
    }

    class Inner {
        void viaOuterField() { repo.all(); }
    }
}
