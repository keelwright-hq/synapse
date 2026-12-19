RACK_ENV = ENV["RACK_ENV"] ||= "development" unless defined?(RACK_ENV)
PADRINO_ROOT = File.expand_path("..", __dir__) unless defined?(PADRINO_ROOT)

require "bundler/setup"
Bundler.require(:default, RACK_ENV)

Padrino.load!
