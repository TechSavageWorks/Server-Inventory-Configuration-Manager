@{
    RootModule        = 'MigrationManager.psm1'
    ModuleVersion     = '1.0.0'
    GUID              = '6f3c8f1e-2b7a-4d1c-9e55-0c9a7f4b2d61'
    Author            = 'TechSavage1989'
    CompanyName       = 'TechSavage1989'
    Copyright         = '(c) TechSavage1989'
    Description       = 'Runs Server Inventory and Migration Manager migration plans and replication jobs through its REST API: status, plans, jobs, sync, test, failover and cutover.'
    PowerShellVersion = '3.0'
    FunctionsToExport = @('Connect-MigrationManager', 'Disconnect-MigrationManager', 'Invoke-MigrationManagerApi',
        'Get-MigrationManagerStatus', 'Get-MigrationManagerServer', 'Get-MigrationManagerPlan', 'Get-MigrationManagerJob',
        'Start-MigrationManagerSync', 'Start-MigrationManagerTest', 'Stop-MigrationManagerTest', 'Start-MigrationManagerFailover',
        'Start-MigrationManagerCutover', 'Start-MigrationManagerVerify', 'Suspend-MigrationManagerJob', 'Resume-MigrationManagerJob')
    CmdletsToExport   = @()
    VariablesToExport = @()
    AliasesToExport   = @()
}
