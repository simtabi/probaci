-module(shop_tests).
-include_lib("eunit/include/eunit.hrl").

add_test() -> ?assertEqual(3, shop:add(1, 2)).
