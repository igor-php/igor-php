<?php
// find_class_files.php
error_reporting(0);
ini_set('display_errors', 0);

$projectRoot = $argv[1] ?? '.';
if (file_exists($projectRoot . '/vendor/autoload.php')) {
    require_once $projectRoot . '/vendor/autoload.php';
}

// We also want to boot the Kernel to get all services autodiscovered
// but without actually running a command.
// We can't easily boot it here without knowing the Kernel class name.
// So we fallback to scanning the definitions from JSON but ADDING 
// a scan of the project directory via class_exists for potential candidates.

$json = file_get_contents('php://stdin');
$data = json_decode($json, true);

$mapping = [];
// Class => whether a shared definition uses it. A parent class or a trait reached only through
// non-shared definitions (a controller, a Livewire component) never holds state across requests.
$classesToCheck = [];
$sharedHierarchy = [];

$definitions = $data['definitions'] ?? [];
$aliases = $data['aliases'] ?? [];

// Follows an alias chain (App\Page -> page_alias -> page) to the ids of the definitions it ends on.
// A target that names no definition can be the class of an inlined one: every definition of that
// class is returned. Nothing found means nothing is known about the sharing.
$resolveDefinitionIds = static function (string $id) use ($definitions, $aliases): array {
    $seen = [];
    while (!isset($definitions[$id]) && isset($aliases[$id]) && !isset($seen[$id])) {
        $seen[$id] = true;
        $target = $aliases[$id];
        $id = (string) (is_array($target) ? ($target['id'] ?? '') : $target);
    }
    if (isset($definitions[$id])) {
        return [$id];
    }
    $ids = [];
    foreach ($definitions as $defId => $def) {
        if (isset($def['class']) && strcasecmp(ltrim((string) $def['class'], '\\'), ltrim($id, '\\')) === 0) {
            $ids[] = (string) $defId;
        }
    }
    return $ids;
};

// A non-shared service injected into a shared one lives as long as that shared service: its
// hierarchy is shared. Service locators are left out, since they build a fresh instance on each
// call: the non-shared controllers they hold are never retained.
$retained = [];
foreach ($definitions as $def) {
    if (!($def['shared'] ?? true) || ltrim((string) ($def['class'] ?? ''), '\\') === 'Symfony\\Component\\DependencyInjection\\ServiceLocator') {
        continue;
    }
    foreach ($def['arguments'] ?? [] as $argument) {
        if (is_array($argument) && isset($argument['id'])) {
            foreach ($resolveDefinitionIds((string) $argument['id']) as $depId) {
                $retained[$depId] = true;
            }
        }
    }
}

$isSharedDefinition = static function (string $id) use ($definitions, $retained): bool {
    return ($definitions[$id]['shared'] ?? true) || isset($retained[$id]);
};

// 1. Classes from definitions
foreach ($definitions as $id => $def) {
    // Placeholders for references Symfony could not resolve (".errored.<id>.<type>"): they carry
    // a type, often an entity typed as a controller argument, but no service of it exists
    if (str_starts_with((string) $id, '.errored.')) {
        continue;
    }
    if (isset($def['class']) && $def['class']) {
        $classesToCheck[$def['class']] = ($classesToCheck[$def['class']] ?? false) || $isSharedDefinition((string) $id);
    }
}

// 2. Classes from aliases
foreach ($aliases as $id => $target) {
    if (class_exists($id) || interface_exists($id) || trait_exists($id)) {
        $targetIds = $resolveDefinitionIds((string) $id);
        // Shared unless every definition the alias ends on is non-shared
        $shared = $targetIds === [] || array_filter($targetIds, $isSharedDefinition) !== [];
        $classesToCheck[$id] = ($classesToCheck[$id] ?? false) || $shared;
    }
}

// 3. Perform Reflection
foreach ($classesToCheck as $class => $isShared) {
    try {
        if (class_exists($class) || interface_exists($class) || trait_exists($class)) {
            $reflection = new ReflectionClass($class);
            
            $hierarchy = [$reflection];
            $current = $reflection;
            while ($parent = $current->getParentClass()) {
                $hierarchy[] = $parent;
                $current = $parent;
            }
            
            $getTraits = function(ReflectionClass $ref, array &$visited = []) use (&$getTraits) {
                $traits = [];
                foreach ($ref->getTraits() as $trait) {
                    $name = $trait->getName();
                    if (!isset($visited[$name])) {
                        $visited[$name] = true;
                        $traits[] = $trait;
                        $traits = array_merge($traits, $getTraits($trait, $visited));
                    }
                }
                return $traits;
            };
            
            $traits = [];
            foreach ($hierarchy as $h) {
                $traits = array_merge($traits, $getTraits($h));
            }
            foreach ($traits as $trait) {
                $hierarchy[] = $trait;
            }
            
            foreach ($hierarchy as $item) {
                $name = $item->getName();
                $file = $item->getFileName();
                if ($isShared) {
                    $sharedHierarchy[$name] = true;
                }
                if ($file && file_exists($file)) {
                    $mapping[$name] = $file;
                }
            }
        }
    } catch (Throwable $e) {}
}

echo json_encode(['files' => (object) $mapping, 'shared' => array_keys($sharedHierarchy)]);
