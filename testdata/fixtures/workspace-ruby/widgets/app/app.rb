module Widgets
  class App < Padrino::Application
    get :health, map: "/health" do
      "ok"
    end
  end
end
