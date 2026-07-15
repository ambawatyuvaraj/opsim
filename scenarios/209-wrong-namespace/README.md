# 209-wrong-namespace — Returns service 'deployed' — into the wrong namespace (junior)

The namespace refactor moved the Deployment and not the Service. Selectors don't cross namespaces.
