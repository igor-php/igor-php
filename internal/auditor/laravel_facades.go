package auditor

import "strings"

// realTimeFacadePrefix starts Laravel's real-time facades: Facades\App\Billing::charge() calls
// charge() on the App\Billing the container gives.
const realTimeFacadePrefix = `Facades\`

// laravelContainer tells whether the service map is the one of a Laravel application.
func (a *Auditor) laravelContainer() bool {
	return a.Symfony != nil && a.Symfony.Container != nil && a.Symfony.Framework == FrameworkLaravel
}

// FacadeService returns the id of the service behind a facade, as igor:dump read it from its
// getFacadeAccessor(), or "" when the class is not a facade.
func (a *Auditor) FacadeService(className string) string {
	if !a.laravelContainer() {
		return ""
	}
	class := normalizeClassName(className)
	if service, ok := a.Symfony.Container.Facades[class]; ok {
		return service
	}
	if service, ok := strings.CutPrefix(class, realTimeFacadePrefix); ok {
		return service
	}
	return ""
}

// ServiceClass returns the class the Laravel container gives for an id ("view", or a class or
// interface it binds), following its aliases, or "" when the map does not tell.
func (a *Auditor) ServiceClass(id string) string {
	if !a.laravelContainer() {
		return ""
	}
	c := a.Symfony.Container
	for seen := map[string]bool{}; !seen[id]; {
		seen[id] = true
		// An id may be bound with its leading backslash
		for _, key := range []string{normalizeClassName(id), `\` + normalizeClassName(id)} {
			if def, ok := c.Definitions[key]; ok && def.Class != "" {
				return normalizeClassName(def.Class)
			}
			if class := c.Services[key]; class != "" {
				return normalizeClassName(class)
			}
			if target := resolveAliasTarget(c.Aliases[key]); target != "" {
				id = target
				break
			}
		}
	}
	return ""
}

// forwardedClasses maps the class of each Laravel manager to the class of its default driver, which
// its __call() forwards the methods it does not declare to: Cache::put() is Repository::put().
func (a *Auditor) forwardedClasses() map[string]string {
	forwards := make(map[string]string)
	if !a.laravelContainer() {
		return forwards
	}
	for manager, driver := range a.Symfony.Container.Forwards {
		class, target := a.ServiceClass(manager), a.ServiceClass(driver)
		if class != "" && target != "" && class != target {
			forwards[class] = target
		}
	}
	return forwards
}
