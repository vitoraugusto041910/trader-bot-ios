#include <Security/Security.h>

void randombytes(unsigned char *ptr, unsigned long long length) {
    if (length == 0) {
        return;
    }
    if (SecRandomCopyBytes(kSecRandomDefault, (size_t)length, ptr) != errSecSuccess) {
        /* Falha de entropia: zera para o chamador detectar chave inválida em vez de seguir com lixo. */
        for (unsigned long long i = 0; i < length; i++) {
            ptr[i] = 0;
        }
    }
}
