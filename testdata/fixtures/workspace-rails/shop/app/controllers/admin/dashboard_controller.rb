class Admin::DashboardController < ApplicationController
  def stats
    render json: { widgets: Widget.count }
  end
end
