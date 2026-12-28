let adds () = Alcotest.(check int) "sum" 3 (Shop.add 1 2)
let () = Alcotest.run "shop" [ ("add", [ ("adds", `Quick, adds) ]) ]
