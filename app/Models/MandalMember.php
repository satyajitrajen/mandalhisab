<?php

namespace App\Models;

use App\Enums\MemberRole;
use App\Traits\HasPrefixedId;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;

class MandalMember extends Model
{
    use HasFactory, HasPrefixedId;

    public $incrementing = false;
    protected $keyType = 'string';

    protected $fillable = [
        'id',
        'mandal_id',
        'user_id',
        'role',
        'area',
        'is_default',
        'is_active',
        'managed_login',
        'joined_at',
    ];

    protected $casts = [
        'role' => MemberRole::class,
        'is_default' => 'boolean',
        'is_active' => 'boolean',
        'managed_login' => 'boolean',
        'joined_at' => 'datetime',
    ];

    public function getIdPrefix(): string
    {
        return 'mm_';
    }

    /**
     * Whether this mandal's admins may reset this person's password or change
     * their name and phone. Only for a login this mandal created, of someone
     * who is not an admin and has never joined another mandal: anything wider
     * would open an account that is not this mandal's to open.
     */
    public function loginIsManaged(): bool
    {
        return $this->managed_login
            && $this->is_active
            && ! $this->isAdmin()
            && ! static::where('user_id', $this->user_id)->whereKeyNot($this->getKey())->exists();
    }

    public function isAdmin(): bool
    {
        return in_array($this->role, [MemberRole::ADMIN, MemberRole::SUPER_ADMIN], true);
    }

    public function mandal(): \Illuminate\Database\Eloquent\Relations\BelongsTo
    {
        return $this->belongsTo(Mandal::class);
    }

    public function user(): \Illuminate\Database\Eloquent\Relations\BelongsTo
    {
        return $this->belongsTo(User::class);
    }
}
