module SuggestSvc
  class App < Padrino::Application
    register Padrino::Helpers

    enable :sessions
    disable :protect_from_csrf
  end
end
