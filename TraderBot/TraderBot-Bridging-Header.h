#import "tweetnacl.h"

void randombytes(unsigned char *ptr, unsigned long long length);
int tb_crypto_sign_seed_keypair(unsigned char *pk, unsigned char *sk, const unsigned char *seed);
