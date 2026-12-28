(ns shop-test
  (:require [clojure.test :refer [deftest is]]
            [shop :as shop]))

(deftest adds
  (is (= 3 (shop/add 1 2))))
