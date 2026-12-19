module SuggestSvc
  class Ranker
    WIDGETS = [
      { id: "w1", name: "Gauge" },
      { id: "w2", name: "Graph" },
      { id: "w3", name: "Grid" }
    ].freeze

    def self.find(id)
      WIDGETS.find { |w| w[:id] == id }
    end

    def initialize(query)
      @query = query.downcase
    end

    def top(n)
      WIDGETS.select { |w| w[:name].downcase.start_with?(@query) }.first(n)
    end
  end
end
