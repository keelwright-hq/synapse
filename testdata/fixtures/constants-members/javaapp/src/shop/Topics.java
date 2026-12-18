package shop;

public final class Topics {
    public static final String ORDER_CREATED = "orders.created.java";
    public static final String PAYMENT = "payments.done";
    public final String INSTANCE_ONLY = "instance";         // not static
    static String NOT_FINAL = "mutable";                    // not final
    public static final String BLOCK = """
        text block""";                                      // text block
}
