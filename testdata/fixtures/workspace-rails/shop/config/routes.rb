Rails.application.routes.draw do
  root "pages#home"
  scope "(:locale)" do
    namespace :api do
      namespace :v1 do
        resources :widgets, only: [:index, :show] do
          collection do
            get :suggest
          end
        end
      end
    end
  end
  namespace :admin do
    get "stats", to: "dashboard#stats"
  end
  mount Billing::Engine => "/billing"
end
