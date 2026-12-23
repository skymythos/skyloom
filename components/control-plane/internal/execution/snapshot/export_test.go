package runtimesnapshot

var ManifestsEqual = manifestsEqual

func (store *S3Store) CatalogTaskKeyForTest(taskID, id string) string {
	return store.catalogTaskKey(taskID, id)
}
