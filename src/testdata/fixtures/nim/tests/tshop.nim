import unittest
import shop

suite "shop":
  test "adds":
    check add(1, 2) == 3
