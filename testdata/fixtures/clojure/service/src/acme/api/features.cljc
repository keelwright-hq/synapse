(ns acme.api.features
  (:require [acme.db.users :as u]
            #?(:clj [acme.api.routes :refer [route]])))

(defn feature-flags [user-id]
  (let [user (u/find-user user-id)]
    #?(:clj  (route :get "/flags" (u/touch! user))
       :cljs (js/console.log user))))

(defn enabled? [flags k]
  (contains? (feature-flags k) flags))
