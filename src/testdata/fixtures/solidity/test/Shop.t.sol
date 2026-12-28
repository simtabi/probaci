// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;

import {Shop} from "../src/Shop.sol";

contract ShopTest {
    function testAdds() public {
        require(new Shop().add(1, 2) == 3, "sum");
    }
}
