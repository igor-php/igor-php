<?php

namespace App\Entity {
    use Doctrine\ORM\Mapping as ORM;
    use Doctrine\ORM\Mapping\Entity;

    #[ORM\Entity]
    class Organization
    {
        private ?int $id = null;

        // Entity-to-entity association on an entity itself is not a shared service leak
        private ?Organization $parent = null;
    }

    /**
     * @ORM\Entity(repositoryClass="App\Repository\AccountRepository")
     */
    class LegacyAccount
    {
        private ?int $id = null;
    }

    #[Entity]
    class DirectImportedEntity
    {
        private ?int $id = null;
    }

    #[\Doctrine\ORM\Mapping\Entity]
    class FullyQualifiedEntity
    {
        private ?int $id = null;
    }

    /**
     * @Entity
     */
    class ShortAnnotatedEntity
    {
        private ?int $id = null;
    }
}

namespace App\Dto {
    class OrganizationSummary
    {
        public function __construct(public readonly int $id) {}
    }
}

namespace App\Service {
    use App\Dto\OrganizationSummary;
    use App\Entity\DirectImportedEntity;
    use App\Entity\FullyQualifiedEntity;
    use App\Entity\LegacyAccount;
    use App\Entity\Organization;
    use App\Entity\ShortAnnotatedEntity;
    use Doctrine\Common\Collections\Collection;
    use Doctrine\ORM\EntityManagerInterface;
    use Doctrine\ORM\EntityRepository;
    use Igor\WorkerSafe;
    use Symfony\Contracts\Service\ResetInterface;

    // Reported: lazy-initialized #[ORM\Entity] cached on a shared service
    class LazyOrganizationContext
    {
        private ?Organization $defaultOrg = null;

        public function __construct(private EntityManagerInterface $em) {}

        public function getDefaultOrg(): ?Organization
        {
            return $this->defaultOrg ??= $this->em->find(Organization::class, 1);
        }
    }

    // Reported: @ORM\Entity cached on a shared service
    class LegacyAccountContext
    {
        private ?LegacyAccount $defaultAccount = null;

        public function __construct(private EntityManagerInterface $em) {}

        public function getDefaultAccount(): ?LegacyAccount
        {
            return $this->defaultAccount ??= $this->em->find(LegacyAccount::class, 1);
        }
    }

    // Reported: promoted readonly constructor property holding an entity
    class PromotedOrganizationService
    {
        public function __construct(
            private readonly Organization $org,
        ) {}
    }

    // Reported: @var array<string, Organization> and @var DirectImportedEntity[] caches
    class OrganizationDirectory
    {
        /** @var array<string, Organization> */
        private array $bySlug = [];

        /** @var DirectImportedEntity[] */
        private array $directList = [];

        /** @var Collection<int, FullyQualifiedEntity> */
        private Collection $collection;

        private ShortAnnotatedEntity|null $shortEntity = null;

        public function remember(string $slug, Organization $org): void
        {
            $this->bySlug[$slug] = $org;
        }
    }

    // Reported: the collection type is written with its full name
    class OrganizationTree
    {
        /** @var \Doctrine\Common\Collections\Collection<int, Organization> */
        private $children;
    }

    // Reported on the write: static property
    class StaticOrganizationRegistry
    {
        private static ?Organization $current = null;

        public static function select(Organization $org): void
        {
            self::$current = $org;
        }
    }

    // Not reported: the entity is let go before the method returns
    class BalancedOrganizationContext
    {
        private ?Organization $current = null;

        public function runAs(Organization $org, callable $task): void
        {
            $this->current = $org;
            try {
                $task();
            } finally {
                $this->current = null;
            }
        }
    }

    // Reported: runAs() puts back the entity of the constructor, which stays between requests
    class SwappedOrganizationContext
    {
        private Organization $current;

        public function __construct(Organization $default)
        {
            $this->current = $default;
        }

        public function runAs(Organization $org, callable $task): void
        {
            $previous = $this->current;
            $this->current = $org;
            try {
                $task();
            } finally {
                $this->current = $previous;
            }
        }
    }

    // Reported: the constructor may return with $current, and only lets go of one entry of $all
    class PartlyClearedOrganizationContext
    {
        private ?Organization $current = null;

        /** @var Organization[] */
        private array $all = [];

        public function __construct(Organization $a, Organization $b, bool $keep)
        {
            $this->all = [$a, $b];
            $this->all[0] = null;
            $this->current = $a;
            if ($keep) {
                return;
            }
            $this->current = null;
        }

        public function runAs(Organization $org, callable $task): void
        {
            [$current, $all] = [$this->current, $this->all];
            $this->current = $org;
            $this->all = [$org];
            try {
                $task();
            } finally {
                $this->current = $current;
                $this->all = $all;
            }
        }
    }

    // Not reported: the constructor lets go of the entity too
    class WarmedUpOrganizationContext
    {
        private ?Organization $current = null;

        public function __construct(Organization $default, callable $warmUp, bool $skip)
        {
            if ($skip) {
                return;
            }
            $this->current = $default;
            $this->current = null;
            $this->current = $default;
            try {
                $warmUp();
            } finally {
                $this->current = null;
            }
        }

        public function runAs(Organization $org, callable $task): void
        {
            $this->current = $org;
            try {
                $task();
            } finally {
                $this->current = null;
            }
        }
    }

    // Reported: nothing calls this reset(), the class neither implements ResetInterface nor is tagged
    class UncalledResetOrganizationContext
    {
        private ?Organization $current;

        public function __construct(Organization $organization)
        {
            $this->current = $organization;
        }

        public function reset(): void
        {
            $this->current = null;
        }
    }

    // Not reported: implements ResetInterface and resets $this->defaultOrg = null
    class ResettableOrganizationContext implements ResetInterface
    {
        private ?Organization $defaultOrg = null;

        public function __construct(private EntityManagerInterface $em) {}

        public function getDefaultOrg(): ?Organization
        {
            return $this->defaultOrg ??= $this->em->find(Organization::class, 1);
        }

        public function reset(): void
        {
            $this->defaultOrg = null;
        }
    }

    // Not reported: stores only the scalar identifier and fetches per request
    class ScalarOrganizationIdService
    {
        private ?int $defaultOrgId = 1;

        /** @var class-string<Organization> */
        private string $entityClass = Organization::class;

        /** @var EntityRepository<Organization> */
        private EntityRepository $repository;

        private ?OrganizationSummary $summary = null;

        public function __construct(EntityRepository $repository)
        {
            $this->repository = $repository;
        }
    }

    // Not reported: #[WorkerSafe] and @igor-ignore exclusions
    class ExcludedEntityService
    {
        #[WorkerSafe]
        private ?Organization $safeOrg = null;

        // @igor-ignore
        private ?Organization $ignoredOrg = null;

        // @igor-ignore
        private ?Organization $ignoredFirst = null,
            $ignoredSecond = null,
            $ignoredThird = null;
    }
}
