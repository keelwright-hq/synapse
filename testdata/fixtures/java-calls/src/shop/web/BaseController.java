package shop.web;

import shop.items.ItemRepository;

public abstract class BaseController {
    protected ItemRepository inherited;
    private ItemRepository hidden;
}
