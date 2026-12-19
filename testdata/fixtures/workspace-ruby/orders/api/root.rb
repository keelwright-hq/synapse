module Orders
  class Root < Grape::API
    prefix :api
    version "v2", using: :path

    resource :orders do
      get do
        Order.all
      end

      route_param :id do
        get :lines do
          Order.find(params[:id]).lines
        end
      end
    end
  end
end
