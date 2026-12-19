(ns acme.api.routes
  (:require [acme.api.features :refer :all]))

(defn route [method path handler]
  {:method method :path path :handler handler})

(defn flags-handler [req]
  (enabled? (feature-flags (:user-id req)) :beta))

(def routes
  [(route :get "/flags" flags-handler)])
