rockspec_format = "3.0"
package = "shop"
version = "0.1-1"
source = { url = "git+https://example.com/shop.git" }
description = { summary = "Adds", license = "MIT" }
dependencies = { "lua >= 5.1", "inspect >= 3.1" }
build = { type = "builtin", modules = { shop = "src/shop.lua" } }
