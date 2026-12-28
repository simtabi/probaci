require "spec"
require "../src/shop"

describe Shop do
  it "adds" do
    Shop.add(1, 2).should eq 3
  end
end
