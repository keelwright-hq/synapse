require "httparty"

module Storefront
  class OrdersApi
    include HTTParty
    base_uri ENV["ORDERS_URL"]

    def self.recent
      get("/api/v2/orders")
    end

    def lines(order_id)
      self.class.get("/api/v2/orders/#{order_id}/lines")
    end
  end
end
