<?php

namespace IgorPhp\IgorBundle\DependencyInjection\Compiler;

use Symfony\Component\DependencyInjection\Compiler\CompilerPassInterface;
use Symfony\Component\DependencyInjection\ContainerBuilder;
use Symfony\Component\DependencyInjection\Definition;
use Symfony\Component\DependencyInjection\Reference;

class IgorDiscoveryPass implements CompilerPassInterface
{
    public function __construct(private ?IgorAliasSnapshotPass $aliasSnapshot = null)
    {
    }

    public function process(ContainerBuilder $container): void
    {
        $serviceMap = [
            'definitions' => [],
            'aliases' => [],
        ];

        foreach ($container->getDefinitions() as $id => $definition) {
            $this->registerDefinition($id, $definition, $container, $serviceMap, $definition->isShared());
            $this->collectInlinedDefinitions($definition, $container, $serviceMap, $definition->isShared());
        }

        // Private aliases are already removed at this stage: restore them from the snapshot
        if ($this->aliasSnapshot !== null) {
            $liveClasses = array_column($serviceMap['definitions'], 'class');
            $serviceMap['aliases'] = $this->aliasSnapshot->getAliases($container, $liveClasses);
        }
        foreach ($container->getAliases() as $id => $alias) {
            $serviceMap['aliases'][$id] = (string) $alias;
        }

        $cacheDir = $container->getParameter('kernel.cache_dir');
        if (!is_dir($cacheDir)) {
            mkdir($cacheDir, 0777, true);
        }

        file_put_contents(
            $cacheDir . '/igor_service_map.json',
            json_encode($serviceMap, JSON_PRETTY_PRINT)
        );
    }

    private function registerDefinition(string $id, Definition $definition, ContainerBuilder $container, array &$serviceMap, bool $isShared): void
    {
        if (isset($serviceMap['definitions'][$id])) {
            return;
        }

        if ($definition->isSynthetic() || !$definition->getClass() || $definition->hasTag('container.excluded')) {
            return;
        }

        // A reference Symfony could not resolve (a controller argument typed with an entity, a
        // missing service) is replaced by a placeholder carrying the type and an error: no object
        // of that class is ever built from it
        if (str_starts_with($id, '.errored.') || $definition->hasErrors()) {
            return;
        }

        $class = $container->getParameterBag()->resolveValue($definition->getClass());
        if (!$class || !is_string($class)) {
            return;
        }

        if (in_array(strtolower($class), ['int', 'float', 'string', 'bool', 'array', 'object', 'iterable', 'mixed', 'void', 'null', 'false', 'true'], true)) {
            return;
        }

        // services_resetter only calls the services tagged kernel.reset: implementing ResetInterface
        // is not enough for a service a bundle registers without autoconfiguration
        $isResettable = $definition->hasTag('kernel.reset');

        $serviceMap['definitions'][$id] = [
            'class' => $class,
            'public' => $definition->isPublic(),
            'shared' => $isShared,
            'resettable' => $isResettable,
            'arguments' => $this->extractDependencies($definition, $container),
            'tags' => $this->exportTags($definition, $class),
        ];

        // DecoratorServicePass moves kernel.reset to the outermost decorator and names the service it
        // decorates in its container.decorator tag, whatever decoration_inner_name renamed it to
        $decorates = $definition->hasTag('container.decorator') ? ($definition->getTag('container.decorator')[0]['inner'] ?? null) : null;
        if (is_string($decorates)) {
            $serviceMap['definitions'][$id]['decorates'] = $decorates;
            // Its id is usually gone by now (inlined into the decorator): export its class too
            $decoratedClass = $container->hasDefinition($decorates)
                ? $container->getParameterBag()->resolveValue($container->getDefinition($decorates)->getClass())
                : $this->aliasSnapshot?->getDecoratedClass($decorates);
            if (is_string($decoratedClass) && $decoratedClass !== '') {
                $serviceMap['definitions'][$id]['decorates_class'] = $decoratedClass;
            }
        }

        $implements = self::entryInterfaces($class);
        if ($implements !== []) {
            $serviceMap['definitions'][$id]['implements'] = $implements;
        }
    }

    /**
     * The request entry points that are not tagged: authenticators are referenced by the firewall,
     * middlewares by the bus configuration, and voters may be registered without autoconfiguration.
     */
    private const ENTRY_INTERFACES = [
        'Symfony\\Component\\Security\\Http\\Authenticator\\AuthenticatorInterface',
        'Symfony\\Component\\Security\\Core\\Authorization\\Voter\\VoterInterface',
        'Symfony\\Component\\Messenger\\Middleware\\MiddlewareInterface',
    ];

    /** @return list<string> the entry point interfaces the class implements */
    private static function entryInterfaces(string $class): array
    {
        $found = [];
        foreach (self::ENTRY_INTERFACES as $interface) {
            try {
                if (interface_exists($interface) && is_a($class, $interface, true)) {
                    $found[] = $interface;
                }
            } catch (\Throwable) {
                // A class whose parent cannot be loaded: not an entry point igor can follow
            }
        }

        return $found;
    }

    /**
     * Exports the tag names, in the format the Laravel map uses: igor folds the services that never
     * run during a request (console.command, data_collector...) by tag. The tags of the request
     * entry points also carry the parameters igor needs to start the reachability walk from them:
     * the event and method of an event listener, the events of a subscriber, the method of a
     * Messenger handler. Those of kernel.reset carry the method services_resetter calls.
     */
    private function exportTags(Definition $definition, string $class): array
    {
        $tags = [];
        foreach ($definition->getTags() as $name => $instances) {
            $parameters = match ($name) {
                'kernel.event_listener' => array_map(static fn (array $attributes): array => self::scalars($attributes, ['event', 'method']), $instances),
                'messenger.message_handler', 'kernel.reset' => array_map(static fn (array $attributes): array => self::scalars($attributes, ['method']), $instances),
                'kernel.event_subscriber' => [['events' => $this->subscribedEvents($class)]],
                default => [],
            };
            $parameters = array_values(array_filter($parameters, static fn (array $p): bool => $p !== [] && $p !== ['events' => []]));
            if ($parameters === []) {
                $tags[] = ['name' => $name];
                continue;
            }
            foreach ($parameters as $p) {
                $tags[] = ['name' => $name, 'parameters' => $p];
            }
        }

        return $tags;
    }

    /** @return array<string, string> the string attributes among $keys */
    private static function scalars(array $attributes, array $keys): array
    {
        $kept = [];
        foreach ($keys as $key) {
            if (isset($attributes[$key]) && is_string($attributes[$key]) && $attributes[$key] !== '') {
                $kept[$key] = $attributes[$key];
            }
        }

        return $kept;
    }

    /**
     * Reads the events of a subscriber as RegisterListenersPass does.
     *
     * @return array<string, list<string>> the methods listening to each event
     */
    private function subscribedEvents(string $class): array
    {
        try {
            if (!class_exists($class) || !is_subclass_of($class, 'Symfony\Component\EventDispatcher\EventSubscriberInterface')) {
                return [];
            }
            $events = [];
            foreach ($class::getSubscribedEvents() as $event => $params) {
                $methods = [];
                if (is_string($params)) {
                    $methods[] = $params;
                } elseif (is_array($params) && is_string($params[0] ?? null)) {
                    $methods[] = $params[0];
                } elseif (is_array($params)) {
                    foreach ($params as $listener) {
                        if (is_array($listener) && is_string($listener[0] ?? null)) {
                            $methods[] = $listener[0];
                        }
                    }
                }
                if (is_string($event) && $methods !== []) {
                    $events[$event] = $methods;
                }
            }

            return $events;
        } catch (\Throwable) {
            return [];
        }
    }

    private function collectInlinedDefinitions(Definition $definition, ContainerBuilder $container, array &$serviceMap, bool $parentShared): void
    {
        $values = [];
        $values[] = $definition->getArguments();

        foreach ($definition->getMethodCalls() as $call) {
            if (isset($call[1]) && is_array($call[1])) {
                $values[] = $call[1];
            }
        }

        $values[] = $definition->getProperties();

        $configurator = $definition->getConfigurator();
        if (is_array($configurator)) {
            $values[] = $configurator;
        }

        $factory = $definition->getFactory();
        if (is_array($factory)) {
            $values[] = $factory;
        }

        $this->extractDefinitionsRecursively($values, $container, $serviceMap, $parentShared);
    }

    private function extractDefinitionsRecursively($data, ContainerBuilder $container, array &$serviceMap, bool $parentShared): void
    {
        if ($data instanceof Definition) {
            $rawClass = $data->getClass();
            if ($rawClass) {
                $resolvedClass = $container->getParameterBag()->resolveValue($rawClass);
                if (is_string($resolvedClass) && $resolvedClass !== '') {
                    $inlinedId = 'inlined.' . $resolvedClass . '.' . spl_object_id($data);
                    // An inlined service is shared if its parent singleton retains it, OR if explicitly marked shared
                    $isShared = $parentShared ? true : $data->isShared();
                    $this->registerDefinition($inlinedId, $data, $container, $serviceMap, $isShared);
                    $this->collectInlinedDefinitions($data, $container, $serviceMap, $isShared);
                }
            }
            return;
        }

        if (is_object($data)) {
            // ServiceClosureArgument wraps definitions inside a closure factory.
            // Since fresh instances can be created on each invocation, the parent does not retain them.
            $isServiceClosure = ($data instanceof \Symfony\Component\DependencyInjection\Argument\ServiceClosureArgument)
                || str_ends_with(get_class($data), 'ServiceClosureArgument');

            $childParentShared = $isServiceClosure ? false : $parentShared;

            if (method_exists($data, 'getValues')) {
                $this->extractDefinitionsRecursively($data->getValues(), $container, $serviceMap, $childParentShared);
                return;
            }
            if (method_exists($data, 'getValue')) {
                $this->extractDefinitionsRecursively($data->getValue(), $container, $serviceMap, $childParentShared);
                return;
            }
        }

        if (is_array($data) || $data instanceof \Traversable) {
            foreach ($data as $item) {
                $this->extractDefinitionsRecursively($item, $container, $serviceMap, $parentShared);
            }
        }
    }

    private function extractDependencies(Definition $definition, ContainerBuilder $container): array
    {
        $deps = [];

        $extract = function ($val) use (&$deps, &$extract, $container) {
            if ($val instanceof Reference) {
                $deps[] = ['type' => 'service', 'id' => (string) $val];
            } elseif ($val instanceof Definition && $val->getClass()) {
                $rawClass = $val->getClass();
                $resolvedClass = $container->getParameterBag()->resolveValue($rawClass);
                if (is_string($resolvedClass) && $resolvedClass !== '') {
                    $deps[] = ['type' => 'service', 'id' => 'inlined.' . $resolvedClass . '.' . spl_object_id($val)];
                }
            } elseif (is_object($val) && method_exists($val, 'getValues')) {
                $extract($val->getValues());
            } elseif (is_object($val) && method_exists($val, 'getValue')) {
                $extract($val->getValue());
            } elseif (is_array($val) || $val instanceof \Traversable) {
                foreach ($val as $subVal) {
                    $extract($subVal);
                }
            }
        };

        foreach ($definition->getArguments() as $arg) {
            $extract($arg);
        }

        foreach ($definition->getMethodCalls() as $call) {
            if (isset($call[1]) && is_array($call[1])) {
                foreach ($call[1] as $arg) {
                    $extract($arg);
                }
            }
        }

        return $deps;
    }
}
