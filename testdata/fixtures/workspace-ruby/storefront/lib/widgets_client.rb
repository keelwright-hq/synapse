require "faraday"

module Storefront
  # Talks to the widgets service through one Faraday connection.
  class WidgetsClient
    def initialize(base_url = ENV.fetch("WIDGETS_URL"))
      @conn = Faraday.new(url: "#{base_url}/api/v1") do |f|
        f.request :json
        f.response :json
      end
    end

    # A relative path joins the connection's /api/v1 base path.
    def suggest(query)
      @conn.get("widgets/suggest", q: query).body
    end

    # A path starting with "/" replaces it, as Faraday does.
    def widget(id)
      get_json("/api/widgets/show/#{id}")
    end

    private

    def get_json(path)
      @conn.get(path).body
    end
  end
end
