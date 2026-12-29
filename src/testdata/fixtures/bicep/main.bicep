param name string

module store 'modules/store.bicep' = {
  name: 'store'
  params: { name: name }
}
