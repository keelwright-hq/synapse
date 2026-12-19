module Api
  module V1
    class WidgetsController < ApplicationController
      def index
        render json: Widget.all
      end

      def show
        render json: Widget.find(params[:id])
      end

      def suggest
        render json: Widget.suggest(params[:q])
      end
    end
  end
end
