(ns acme.api.session
  "Session handling for the feature API."
  (:require [clojure.string :as str]
            [acme.db.users :as users :refer [find-user]]
            [ring.util.response :refer [response]])
  (:import (java.util UUID)))

(def cookie-name "acme-session")

(s/defschema Session
  {:id s/Str :user-id s/Int})

(defprotocol SessionStore
  (load-session [store id] "Reads one session.")
  (save-session! [store session]))

(defrecord MemoryStore [state]
  SessionStore
  (load-session [_ id] (get @state id))
  (save-session! [_ session]
    (swap! state assoc (:id session) session)))

(defn- new-id []
  (str (UUID/randomUUID)))

(defn wrap-session
  "Ring middleware: loads the session named by the cookie."
  [handler store]
  (fn [request]
    (let [id      (get-in request [:cookies cookie-name :value])
          session (when id (load-session store id))]
      (handler (assoc request :session session)))))

(defmulti render-error :type)

(defmethod render-error :not-found [err]
  {:status 404 :body (:message err)})

(defmethod render-error :default [err]
  {:status 500 :body (str/upper-case (:message err))})

(defn post-feature
  ([request] (post-feature request {}))
  ([request opts]
   (let [user (find-user (:user-id (:session request)))]
     (if-not user
       (render-error {:type :not-found :message "no user"})
       (do (users/touch! user)
           (response {:id (new-id) :opts opts}))))))

(def app
  (-> {:post post-feature}
      (wrap-session (->MemoryStore (atom {})))))

(comment
  (post-feature {:session {:user-id 1}}))
