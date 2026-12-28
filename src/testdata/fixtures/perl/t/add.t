use strict;
use warnings;
use Test::More;
use Shop;

is( Shop::add( 1, 2 ), 3, 'adds' );
done_testing;
