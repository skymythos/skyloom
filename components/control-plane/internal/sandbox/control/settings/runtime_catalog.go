package sandboxsettings

import (
	"reflect"
	"slices"
	"strconv"
)

const (
	RuntimeCPURequestMillis = 2000
	RuntimeMemoryRequestMiB = 4096
)

// hydrateRuntimeCatalog 为缺少新字段的历史目录提供无损投影。
// 不写回 revision，不修改原镜像、资源或隐藏配置；下次显式 CAS 保存时持久化。
// nil 表示旧载荷缺字段，已保存的空目录不能被重新填充。
func hydrateRuntimeCatalog(value *Catalog) {
	hydrateImageDirectory(value)
	hydrateDiskDirectory(value)
}

func hydrateImageDirectory(value *Catalog) {
	if value.Images != nil {
		return
	}
	value.Images = []RuntimeImage{}
	for _, image := range value.Development.Images {
		value.Images = append(value.Images, RuntimeImage{ID: image.ID, Name: image.Name, Image: image.Image, Enabled: true, Uses: []string{"development"}})
	}
	value.Workflow.ImageID = appendRuntimeImage(value, "workflow", value.Workflow.Image, "workflow")
	if value.Agents.Image != "" {
		value.Agents.ImageID = appendRuntimeImage(value, "agents", value.Agents.Image, "agents")
	}
}

func hydrateDiskDirectory(value *Catalog) {
	if value.Development.Disks != nil {
		return
	}
	value.Development.Disks = []DiskTemplate{}
	for _, size := range diskProjectionSizes(value.Development.Sizes) {
		capacity := size.DiskGiB
		if capacity == 0 {
			capacity = 50
		}
		id := "disk-" + strconv.Itoa(capacity)
		if _, found := findDisk(value.Development.Disks, id); !found {
			value.Development.Disks = append(value.Development.Disks, DiskTemplate{ID: id, Name: strconv.Itoa(capacity) + " GiB", CapacityGiB: capacity})
		}
		if size.ID == value.Development.DefaultSizeID {
			value.Development.DefaultDiskID = id
		}
	}
}

func diskProjectionSizes(sizes []ResourceTemplate) []ResourceTemplate {
	filtered := make([]ResourceTemplate, 0, len(sizes))
	for _, size := range sizes {
		if NormalizeTier(size.Tier) != TierCompanion {
			filtered = append(filtered, size)
		}
	}
	if len(filtered) > 0 {
		return filtered
	}
	return sizes
}

func appendRuntimeImage(value *Catalog, prefix, image, use string) string {
	for index := range value.Images {
		item := &value.Images[index]
		if item.Image == image {
			if !containsUse(item.Uses, use) {
				item.Uses = append(item.Uses, use)
			}
			return item.ID
		}
	}
	id := prefix
	for suffix := 1; ; suffix++ {
		if _, found := findRuntimeImage(value.Images, id); !found {
			value.Images = append(value.Images, RuntimeImage{ID: id, Name: prefix, Image: image, Enabled: true, Uses: []string{use}})
			return id
		}
		id = prefix + "-" + strconv.Itoa(suffix)
	}
}

func findRuntimeImage(images []RuntimeImage, id string) (RuntimeImage, bool) {
	for _, image := range images {
		if image.ID == id {
			return image, true
		}
	}
	return RuntimeImage{}, false
}

func imageUsable(images []RuntimeImage, id, use string) bool {
	image, found := findRuntimeImage(images, id)
	if !found || !image.Enabled {
		return false
	}
	return slices.Contains(image.Uses, use)
}

func findDisk(disks []DiskTemplate, id string) (DiskTemplate, bool) {
	for _, disk := range disks {
		if disk.ID == id {
			return disk, true
		}
	}
	return DiskTemplate{}, false
}

func validateRuntimeDirectory(value Catalog) bool {
	seen := map[string]bool{}
	for _, image := range value.Images {
		if !templateIDPattern.MatchString(image.ID) || image.Name == "" || !validImage(image.Image) || seen[image.ID] || !validImageUses(image.Uses) {
			return false
		}
		seen[image.ID] = true
	}
	return validateDiskDirectory(value.Development)
}

func validateDiskDirectory(value DevelopmentCatalog) bool {
	if value.Disks == nil {
		return true
	}
	seen := map[string]bool{}
	for _, disk := range value.Disks {
		if !templateIDPattern.MatchString(disk.ID) || disk.Name == "" || disk.CapacityGiB < 1 || disk.CapacityGiB > 65536 || seen[disk.ID] {
			return false
		}
		seen[disk.ID] = true
	}
	return seen[value.DefaultDiskID]
}

func validImageUses(uses []string) bool {
	seen := map[string]bool{}
	for _, use := range uses {
		if use != "development" && use != "workflow" && use != "agents" || seen[use] {
			return false
		}
		seen[use] = true
	}
	return true
}

// reconcileRuntimeImages 保留旧客户端的镜像修改语义，并更新兼容投影。
func reconcileRuntimeImages(previous Catalog, value *Catalog) {
	reconcileDevelopmentImages(previous, value)
	reconcileFixedImage(previous.Workflow, &value.Workflow, value, "workflow")
	reconcileFixedImage(previous.Agents, &value.Agents, value, "agents")
	for _, image := range value.Images {
		if !imageUsable(value.Images, image.ID, "development") {
			continue
		}
		legacy, found := findImage(value.Development.Images, image.ID)
		if !found {
			legacy = ImageTemplate{ID: image.ID, OperatingSystem: "linux"}
		}
		legacy.Name, legacy.Image = image.Name, image.Image
		value.Development.Images = upsertLegacyImage(value.Development.Images, legacy)
	}
}

func upsertLegacyImage(images []ImageTemplate, image ImageTemplate) []ImageTemplate {
	for index := range images {
		if images[index].ID == image.ID {
			images[index] = image
			return images
		}
	}
	return append(images, image)
}

func reconcileDevelopmentImages(previous Catalog, next *Catalog) {
	for _, legacy := range next.Development.Images {
		old, found := findImage(previous.Development.Images, legacy.ID)
		if !found || legacy.Image == old.Image {
			continue
		}
		for index := range next.Images {
			item := &next.Images[index]
			if item.ID == legacy.ID && item.Image == old.Image {
				item.Image = legacy.Image
			}
		}
	}
}

func reconcileFixedImage(previous FixedRuntimeTemplate, next *FixedRuntimeTemplate, catalog *Catalog, use string) {
	if next.ImageID == "" {
		next.ImageID = previous.ImageID
	}
	image, found := findRuntimeImage(catalog.Images, next.ImageID)
	if !found {
		return
	}
	if next.ImageID == previous.ImageID && next.Image != previous.Image && image.Image == previous.Image {
		next.ImageID = appendRuntimeImage(catalog, use, next.Image, use)
		return
	}
	next.Image = image.Image
}

func containsUse(uses []string, use string) bool {
	return slices.Contains(uses, use)
}

func preserveRuntimeDirectories(previous Catalog, next *Catalog) {
	previous = cloneCatalog(previous)
	if next.Images == nil {
		next.Images = previous.Images
	}
	if next.Development.Disks == nil {
		next.Development.Disks = previous.Development.Disks
		next.Development.DefaultDiskID = previous.Development.DefaultDiskID
	}
}

func validNewImageReferences(previous, next Catalog) bool {
	oldDevelopment, development := previous.Development, next.Development
	oldDevelopment.Images, development.Images = nil, nil
	if !reflect.DeepEqual(oldDevelopment, development) && !imageUsable(next.Images, next.Development.DefaultImageID, "development") {
		return false
	}
	return validFixedImageReference(previous.Workflow, next.Workflow, next.Images, "workflow") &&
		validFixedImageReference(previous.Agents, next.Agents, next.Images, "agents")
}

func validFixedImageReference(previous, next FixedRuntimeTemplate, images []RuntimeImage, use string) bool {
	previous.Image, next.Image = "", ""
	if reflect.DeepEqual(previous, next) {
		return true
	}
	return imageUsable(images, next.ImageID, use)
}

func validImageDirectoryEdits(previous, next Catalog) bool {
	for _, image := range next.Images {
		old, exists := findRuntimeImage(previous.Images, image.ID)
		if !exists && len(image.Uses) == 0 {
			return false
		}
		if exists && image.Image == old.Image {
			continue
		}
		if !digestImagePattern.MatchString(image.Image) || repeatedImageAddress(next.Images, image) {
			return false
		}
	}
	return true
}

func repeatedImageAddress(images []RuntimeImage, candidate RuntimeImage) bool {
	for _, image := range images {
		if image.ID != candidate.ID && image.Image == candidate.Image {
			return true
		}
	}
	return false
}

func validResourceEdits(previous, next Catalog) bool {
	for _, size := range next.Development.Sizes {
		old, found := findResource(previous.Development.Sizes, size.ID)
		if (!found || !sameCompute(old, size) || NormalizeTier(old.Tier) != NormalizeTier(size.Tier)) && !validDevelopmentResourceRequests(size) {
			return false
		}
	}
	return (sameCompute(previous.Workflow.Resources, next.Workflow.Resources) || fixedRuntimeRequests(next.Workflow.Resources)) &&
		(sameCompute(previous.Agents.Resources, next.Agents.Resources) || fixedRuntimeRequests(next.Agents.Resources))
}

func sameCompute(previous, next ResourceTemplate) bool {
	return previous.CPURequestMillis == next.CPURequestMillis && previous.MemoryRequestMiB == next.MemoryRequestMiB && previous.CPULimitMillis == next.CPULimitMillis && previous.MemoryLimitMiB == next.MemoryLimitMiB
}

func validDevelopmentResourceRequests(value ResourceTemplate) bool {
	if NormalizeTier(value.Tier) == TierCompanion {
		return value.CPURequestMillis >= CompanionMinCPURequestMillis && value.MemoryRequestMiB >= CompanionMinMemoryRequestMiB
	}
	return fixedRuntimeRequests(value)
}

func fixedRuntimeRequests(value ResourceTemplate) bool {
	return value.CPURequestMillis == RuntimeCPURequestMillis && value.MemoryRequestMiB == RuntimeMemoryRequestMiB
}
