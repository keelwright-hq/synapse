require_relative "../ranker"

SuggestSvc::App.controllers :widgets do
  # GET /api/v1/widgets/suggest?q=...
  get :suggest, map: "/v1/widgets/suggest", provides: :json do
    query = params[:q].to_s.strip
    halt 400, { error: "q is required" }.to_json if query.empty?
    SuggestSvc::Ranker.new(query).top(10).to_json
  end

  # GET /api/v1/widgets/:id
  get :show, map: "/v1/widgets/:id", provides: :json do
    widget = SuggestSvc::Ranker.find(params[:id])
    halt 404 unless widget
    widget.to_json
  end
end
