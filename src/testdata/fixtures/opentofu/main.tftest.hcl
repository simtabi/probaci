run "names" {
  command = plan

  assert {
    condition     = output.name == "shop"
    error_message = "wrong name"
  }
}
