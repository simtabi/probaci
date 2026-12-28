import gleeunit
import shop

pub fn main() {
  gleeunit.main()
}

pub fn add_test() {
  assert shop.add(1, 2) == 3
}
