module Billing
  class InvoicesController < ApplicationController
    def show
      render json: Invoice.find(params[:id])
    end
  end
end
