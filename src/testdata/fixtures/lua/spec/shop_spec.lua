local shop = require("shop")

describe("shop", function()
  it("adds", function()
    assert.are.equal(3, shop.add(1, 2))
  end)
end)
