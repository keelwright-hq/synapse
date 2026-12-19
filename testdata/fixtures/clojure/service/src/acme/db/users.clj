(ns acme.db.users)

(defn find-user [id]
  (when (pos? id) {:id id}))

(defn touch! [user]
  (assoc user :touched true))

(defprotocol Keyed
  (key-of [x]))

;; Extending a Java class: the method lives in this namespace.
(extend-protocol Keyed
  java.util.Map
  (key-of [m] (find-user (get m :id))))
