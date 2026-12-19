Widgets::App.controllers :widgets do
  get :suggest, map: "/v1/widgets/suggest" do
    json(suggest(params[:q]))
  end

  get :show, with: :id do
    json(find(params[:id]))
  end
end
