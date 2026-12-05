<?php

namespace App\Service;

class InMemoryWishlist implements WishlistInterface
{
    private array $items = [];

    public function addItem(string $product): void
    {
        $this->items[] = $product;
    }

    public function getItems(): array
    {
        return $this->items;
    }
}
