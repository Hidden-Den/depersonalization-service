package keymanager_test

import "dep_service/pkg/depmap"

// writeKey writes an encrypted .depmap key holding the given token-to-original pairs.
func writeKey(keyPath, password, origFileName string, mappings map[string]string) error {
	dm := depmap.New(origFileName)
	for k, v := range mappings {
		dm.Put(k, v)
	}
	return dm.SaveFile(keyPath, password)
}
