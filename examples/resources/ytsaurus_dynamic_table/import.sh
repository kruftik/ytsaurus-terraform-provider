# Import by absolute path, object ID, or #object-id.
# After import, the first plan converges attributes to the configuration
# (the managed-attributes view cannot be reconstructed from the cluster alone).
terraform import ytsaurus_dynamic_table.access_log_queue //sys/admin/cypress_logs/master_access/latest
