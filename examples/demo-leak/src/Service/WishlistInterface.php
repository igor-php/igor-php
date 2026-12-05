<?php

namespace App\Service;

interface WishlistInterface
{
    public function addItem(string $product): void;

    public function getItems(): array;
}
