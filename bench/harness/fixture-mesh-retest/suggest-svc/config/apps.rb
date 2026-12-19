Padrino.configure_apps do
  set :session_secret, ENV.fetch("SESSION_SECRET", "dev")
end

# Every route of the app is served under /api.
Padrino.mount("SuggestSvc::App", app_file: Padrino.root("app/app.rb")).to("/api")
