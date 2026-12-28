module Main (main) where

import Shop (add)
import Test.HUnit

main :: IO ()
main = runTestTTAndExit (TestCase (assertEqual "adds" 3 (add 1 2)))
