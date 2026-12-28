BeforeAll { Import-Module "$PSScriptRoot/../Shop.psm1" -Force }

Describe "Get-Sum" {
    It "adds" { Get-Sum 1 2 | Should -Be 3 }
}
