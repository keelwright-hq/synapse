builder.AddEventBus("bus")
    .AddSubscription<OrderPaidIntegrationEvent, OrderPaidUiHandler>();
