require "net/http"

module Storefront
  module Inventory
    WIDGETS = ENV.fetch("WIDGETS_URL")

    def self.suggestions(query)
      uri = URI("#{WIDGETS}/api/v1/widgets/suggest?q=#{query}")
      Net::HTTP.get_response(uri)
    end
  end
end
