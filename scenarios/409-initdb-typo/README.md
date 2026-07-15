# 409-initdb-typo — Events DB bootstraps, executes its init script, and dies (junior)

The image runs every file in docker-entrypoint-initdb.d and treats failure as fatal. One typo, no database.
