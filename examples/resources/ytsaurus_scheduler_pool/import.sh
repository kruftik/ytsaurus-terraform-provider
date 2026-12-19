# Import by pool tree and pool name, including nested pools.
terraform import ytsaurus_scheduler_pool.example default/analytics

# Import by ObjectID (the # prefix is required).
terraform import ytsaurus_scheduler_pool.example '#1-2-3-4'
