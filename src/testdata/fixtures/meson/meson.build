project('shop', 'cpp', default_options: ['cpp_std=c++20'])
shop = library('shop', 'src/shop.cpp')
test('adds', executable('shop_test', 'tests/shop_test.cpp', link_with: shop))
