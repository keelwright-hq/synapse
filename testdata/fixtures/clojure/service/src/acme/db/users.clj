(ns acme.db.users)

(defn find-user [id]
  (when (pos? id) {:id id}))

(defn touch! [user]
  (assoc user :touched true))
